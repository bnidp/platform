"""Runs before OpenBao and Kanidm start, in their pod: a full volume is copied to the backup storage, an empty
one is filled from the last copy. Nothing else has the files open here, which is how both projects want a
copy of their storage to be made.

A failed copy does not keep the server down: the keeper reports that it is missing. A failed restore does,
because an empty server would start in its place.
"""

import base64
import os
import shutil
import tarfile
import tempfile
from datetime import UTC, datetime
from pathlib import Path

import boto3
from botocore.config import Config
from botocore.exceptions import BotoCoreError, ClientError

DATA = Path("/data")
# While it exists, a restore has not finished.
PARTIAL = DATA / ".restore"
SECRET = Path("/etc/backup-storage")


def setting(name: str) -> str:
    return (SECRET / name).read_text().strip()


ENCRYPTION = {"SSECustomerAlgorithm": "AES256", "SSECustomerKey": base64.b64decode(setting("encryption-key"))}


def upload(s3: boto3.client, bucket: str) -> None:
    key = f"snapshots/{datetime.now(UTC):%Y-%m-%dT%H-%M-%SZ}.tar.gz"
    with tempfile.TemporaryFile(dir="/tmp") as spool:
        with tarfile.open(fileobj=spool, mode="w:gz") as archive:
            for entry in sorted(DATA.iterdir()):
                archive.add(entry, arcname=entry.name)
        size = spool.tell()
        spool.seek(0)
        s3.upload_fileobj(spool, bucket, key, ExtraArgs=ENCRYPTION)
    print(f"copied {DATA} to {bucket}/{key}, {size} bytes")


def restore(s3: boto3.client, bucket: str) -> None:
    if PARTIAL.exists():
        for entry in DATA.iterdir():
            if entry != PARTIAL:
                shutil.rmtree(entry) if entry.is_dir() else entry.unlink()
        shutil.rmtree(PARTIAL)
    pages = s3.get_paginator("list_objects_v2").paginate(Bucket=bucket, Prefix="snapshots/")
    keys = sorted(found["Key"] for page in pages for found in page.get("Contents", []))
    if not keys:
        print(f"{bucket} has no snapshot: starting empty")
        return
    PARTIAL.mkdir()
    with tempfile.TemporaryFile(dir="/tmp") as spool:
        s3.download_fileobj(bucket, keys[-1], spool, ExtraArgs=ENCRYPTION)
        spool.seek(0)
        with tarfile.open(fileobj=spool, mode="r:gz") as archive:
            archive.extractall(PARTIAL, filter="data")
    for entry in PARTIAL.iterdir():
        entry.rename(DATA / entry.name)
    PARTIAL.rmdir()
    print(f"restored {DATA} from {bucket}/{keys[-1]}")


def main() -> None:
    s3 = boto3.client(
        "s3", endpoint_url=setting("endpoint"), region_name=setting("region"),
        aws_access_key_id=setting("ACCESS_KEY_ID"), aws_secret_access_key=setting("ACCESS_SECRET_KEY"),
        verify=str(SECRET / "ca.crt"),
        config=Config(connect_timeout=5, read_timeout=30, retries={"total_max_attempts": 3},
                      s3={"addressing_style": "path"}),
    )
    bucket = setting("bucket")
    if PARTIAL.exists() or not any(DATA.iterdir()):
        restore(s3, bucket)
        return
    try:
        upload(s3, bucket)
    except (ClientError, BotoCoreError, OSError) as error:
        print(f"ERROR: {os.environ['HOSTNAME']} starts without a new snapshot: {type(error).__name__} {error}")


main()
