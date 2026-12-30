"""Keeps the backup storage and the cluster in step, once every INTERVAL seconds.

For every namespace with something to back up: a bucket, a user that reaches only this bucket, and the
Secret backup-storage, for a database of the platform also with the key its application encrypts with. For every database: where its next archive goes, whether it starts from an older
one, and a base backup a day. For OpenBao and Kanidm: a restart a day, because they are copied while they
do not run (snapshot.py). What is wrong goes to ConfigMap backup-system/status and to /metrics.

An archive is never continued: each time a database is made it writes to the next number,
<bucket>/<database>/<number>/, and starts from the last one before it. docs/backup.md has the rules.
"""

import base64
import hashlib
import hmac
import http.server
import json
import os
import ssl
import sys
import threading
import time
import urllib.error
import urllib.request
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import boto3
from botocore.config import Config
from botocore.exceptions import BotoCoreError, ClientError

INTERVAL = 20
RETENTION = timedelta(days=14)
# A backup is due every day at this hour (UTC), or as soon as the cluster runs again.
DAILY_HOUR = 1
TOO_OLD = timedelta(hours=26)
RETRY = timedelta(hours=1)
KEEP_SNAPSHOTS = 7
SECRET = "backup-storage"
ARCHIVE = "platform.bnidp.io/archive"
RESTORE_TO = "platform.bnidp.io/restore-to"
PLUGIN = "barman-cloud.cloudnative-pg.io"
CNPG = "/apis/postgresql.cnpg.io/v1"
BARMAN = "/apis/barmancloud.cnpg.io/v1"
STORAGE = Path("/etc/storage")
ACCOUNT = Path("/var/run/secrets/kubernetes.io/serviceaccount")

Object = dict[str, Any]


class Held(Exception):
    """A database must not be made before a person has decided."""


def setting(name: str) -> str:
    return (STORAGE / name).read_text().strip()


def now() -> datetime:
    return datetime.now(UTC)


def parse_time(value: str) -> datetime:
    parsed = datetime.fromisoformat(value)
    if parsed.tzinfo is None:
        raise ValueError(f"{value!r} has no time zone")
    return parsed


class Kubernetes:
    def __init__(self) -> None:
        self.tls = ssl.create_default_context(cafile=str(ACCOUNT / "ca.crt"))

    def request(self, method: str, path: str, body: Object | None) -> Object:
        content = "application/merge-patch+json" if method == "PATCH" else "application/json"
        request = urllib.request.Request(
            f"https://kubernetes.default.svc{path}",
            method=method,
            data=None if body is None else json.dumps(body).encode(),
            # The token is replaced every hour.
            headers={"Authorization": f"Bearer {(ACCOUNT / 'token').read_text()}", "Content-Type": content},
        )
        try:
            with urllib.request.urlopen(request, context=self.tls, timeout=15) as answer:
                return json.load(answer)
        except urllib.error.HTTPError as error:
            error.msg = f"{method} {path}: {error.read().decode()[:300]}"
            raise

    def find(self, path: str) -> Object | None:
        try:
            return self.request("GET", path, None)
        except urllib.error.HTTPError as error:
            if error.code == 404:
                return None
            raise

    def items(self, path: str) -> list[Object]:
        found = self.find(path)  # None: the CRD is not there yet
        return [] if found is None else found["items"]

    def put(self, collection: str, wanted: Object) -> None:
        """Create the object, or merge what is wanted into it."""
        path = f"{collection}/{wanted['metadata']['name']}"
        if self.find(path) is None:
            self.request("POST", collection, wanted)
        else:
            self.request("PATCH", path, wanted)


class Storage:
    def __init__(self) -> None:
        options: Object = {
            "endpoint_url": setting("endpoint"),
            "region_name": setting("region"),
            "aws_access_key_id": setting("ACCESS_KEY_ID"),
            "aws_secret_access_key": setting("ACCESS_SECRET_KEY"),
            "verify": str(STORAGE / "ca.crt"),
            "config": Config(connect_timeout=5, read_timeout=30, retries={"total_max_attempts": 2},
                             s3={"addressing_style": "path"}),
        }
        self.s3 = boto3.client("s3", **options)
        self.iam = boto3.client("iam", **options)
        self.complete: dict[str, datetime] = {}

    def encryption_key(self, bucket: str) -> bytes:
        """The key of a bucket, or of something else. It is derived, so it is the same after the cluster is gone."""
        return hmac.digest(setting("encryption-master").encode(), bucket.encode(), hashlib.sha256)

    def ensure_user(self, bucket: str, may_delete: bool) -> None:
        if bucket not in [b["Name"] for b in self.s3.list_buckets()["Buckets"]]:
            self.s3.create_bucket(Bucket=bucket)
        try:
            self.iam.create_user(UserName=bucket)
        except ClientError as error:
            if error.response["Error"]["Code"] != "EntityAlreadyExists":
                raise
        actions = ["s3:GetObject", "s3:PutObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"]
        if may_delete:
            actions.append("s3:DeleteObject")
        self.iam.put_user_policy(UserName=bucket, PolicyName="own-bucket", PolicyDocument=json.dumps({
            "Version": "2012-10-17",
            "Statement": [
                {"Effect": "Allow", "Action": ["s3:ListBucket"], "Resource": f"arn:aws:s3:::{bucket}"},
                {"Effect": "Allow", "Action": actions, "Resource": f"arn:aws:s3:::{bucket}/*"},
            ],
        }))

    def keys(self, user: str) -> list[str]:
        try:
            return [k["AccessKeyId"] for k in self.iam.list_access_keys(UserName=user)["AccessKeyMetadata"]]
        except ClientError as error:
            if error.response["Error"]["Code"] == "NoSuchEntity":
                return []
            raise

    def new_key(self, user: str) -> tuple[str, str]:
        for old in self.keys(user):
            self.iam.delete_access_key(UserName=user, AccessKeyId=old)
        key = self.iam.create_access_key(UserName=user)["AccessKey"]
        return key["AccessKeyId"], key["SecretAccessKey"]

    def directories(self, bucket: str, prefix: str) -> list[str]:
        pages = self.s3.get_paginator("list_objects_v2").paginate(Bucket=bucket, Prefix=prefix, Delimiter="/")
        return [found["Prefix"].removeprefix(prefix).rstrip("/")
                for page in pages for found in page.get("CommonPrefixes", [])]

    def objects(self, bucket: str, prefix: str) -> list[Object]:
        pages = self.s3.get_paginator("list_objects_v2").paginate(Bucket=bucket, Prefix=prefix)
        return [found for page in pages for found in page.get("Contents", [])]

    def generations(self, bucket: str, cluster: str) -> list[int]:
        # The storage lists a directory for a while after its last object is gone.
        return sorted(int(name) for name in self.directories(bucket, f"{cluster}/")
                      if self.s3.list_objects_v2(Bucket=bucket, Prefix=f"{cluster}/{name}/", MaxKeys=1)["KeyCount"])

    def base_backups(self, bucket: str, cluster: str, generation: int) -> list[datetime]:
        """When each complete base backup of an archive ended."""
        prefix = f"{cluster}/{generation}/{cluster}/base/"
        ends = []
        for backup in self.directories(bucket, prefix):
            info = f"{bucket}/{prefix}{backup}/backup.info"
            if info not in self.complete:
                end = self.end_of_backup(bucket, f"{prefix}{backup}/backup.info")
                if end is None:
                    continue
                self.complete[info] = end
            ends.append(self.complete[info])
        return sorted(ends)

    def end_of_backup(self, bucket: str, key: str) -> datetime | None:
        try:
            answer = self.s3.get_object(Bucket=bucket, Key=key, SSECustomerAlgorithm="AES256",
                                        SSECustomerKey=self.encryption_key(bucket))
        except ClientError as error:
            if error.response["Error"]["Code"] == "NoSuchKey":
                return None
            raise
        fields = dict(line.split("=", 1) for line in answer["Body"].read().decode().splitlines() if "=" in line)
        if fields.get("status") != "DONE":
            return None
        return parse_time(fields["end_time"].strip("'\""))

    def delete(self, bucket: str, objects: list[Object]) -> None:
        for found in objects:
            self.s3.delete_object(Bucket=bucket, Key=found["Key"])


def last_due() -> datetime:
    due = now().replace(hour=DAILY_HOUR, minute=0, second=0, microsecond=0)
    return due if due <= now() else due - timedelta(days=1)


class Keeper:
    def __init__(self) -> None:
        self.kubernetes = Kubernetes()
        self.storage = Storage()
        self.problems: dict[str, str] = {}
        self.last: dict[str, datetime] = {}
        self.finished = 0.0
        self.users: set[str] = set()

    def ensure_access(self, namespace: str, may_delete: bool, more: dict[str, str]) -> None:
        if namespace not in self.users:
            self.storage.ensure_user(namespace, may_delete)
            self.users.add(namespace)
        collection = f"/api/v1/namespaces/{namespace}/secrets"
        secret = self.kubernetes.find(f"{collection}/{SECRET}")
        known = "" if secret is None else base64.b64decode(secret["data"]["ACCESS_KEY_ID"]).decode()
        if known and known in self.storage.keys(namespace):
            return
        access, key = self.storage.new_key(namespace)
        self.kubernetes.put(collection, {
            "apiVersion": "v1", "kind": "Secret", "metadata": {"name": SECRET, "namespace": namespace},
            "stringData": {
                "ACCESS_KEY_ID": access, "ACCESS_SECRET_KEY": key, "ca.crt": setting("ca.crt"),
                "encryption-key": base64.b64encode(self.storage.encryption_key(namespace)).decode(),
                "bucket": namespace, "endpoint": setting("endpoint"), "region": setting("region"),
            } | more,
        })
        print(f"{namespace}: new credentials for its bucket", flush=True)

    # --- databases

    def object_store(self, namespace: str, name: str, cluster: str, generation: int, annotations: Object) -> Object:
        reference = {"name": SECRET}
        return {
            "apiVersion": "barmancloud.cnpg.io/v1", "kind": "ObjectStore",
            "metadata": {"name": name, "namespace": namespace, "annotations": annotations},
            "spec": {
                "retentionPolicy": f"{RETENTION.days}d",
                "configuration": {
                    "destinationPath": f"s3://{namespace}/{cluster}/{generation}",
                    "endpointURL": setting("endpoint"),
                    "endpointCA": reference | {"key": "ca.crt"},
                    "s3Credentials": {
                        "accessKeyId": reference | {"key": "ACCESS_KEY_ID"},
                        "secretAccessKey": reference | {"key": "ACCESS_SECRET_KEY"},
                        "sseCustomerKey": reference | {"key": "encryption-key"},
                    },
                    "wal": {"compression": "gzip"},
                    "data": {"compression": "gzip"},
                },
                "instanceSidecarConfiguration": {
                    "env": [{"name": "AWS_DEFAULT_REGION", "value": setting("region")}],
                    "resources": {"requests": {"cpu": "10m", "memory": "64Mi"}, "limits": {"memory": "256Mi"}},
                },
            },
        }

    def source_for(self, namespace: str, cluster: str, target: str | None) -> int | None:
        """The archive a new database starts from; None when there never was one."""
        generations = self.storage.generations(namespace, cluster)
        if not generations:
            return None
        if target is not None:
            for generation in reversed(generations):
                if any(end <= parse_time(target) for end in self.storage.base_backups(namespace, cluster, generation)):
                    return generation
            raise Held(f"no base backup is older than {target}")
        if not self.storage.base_backups(namespace, cluster, generations[-1]):
            raise Held(f"its last archive, number {generations[-1]}, has no complete base backup; "
                       "choose a time with mise run db:restore")
        return generations[-1]

    def prepare_archive(self, namespace: str, cluster: str, store: Object | None) -> None:
        """No such database exists: decide what the next one starts from and where it writes."""
        collection = f"{BARMAN}/namespaces/{namespace}/objectstores"
        annotations = {} if store is None else store["metadata"].get("annotations", {})
        target = annotations.get(RESTORE_TO)
        following = max(self.storage.generations(namespace, cluster), default=0) + 1
        try:
            source = self.source_for(namespace, cluster, target)
        except (Held, ValueError) as error:
            self.kubernetes.put(
                collection, self.object_store(namespace, cluster, cluster, following, {ARCHIVE: "held"}))
            raise Held(f"it is not made: {error}") from error
        restore = f"{cluster}-restore"
        if source is None:
            if self.kubernetes.find(f"{collection}/{restore}") is not None:
                self.kubernetes.request("DELETE", f"{collection}/{restore}", None)
        else:
            self.kubernetes.put(collection, self.object_store(namespace, restore, cluster, source, {RESTORE_TO: target}))
        # Last: this admits the Cluster (policies/databases.yaml).
        self.kubernetes.put(collection, self.object_store(namespace, cluster, cluster, following, {ARCHIVE: "free"}))

    def back_up(self, namespace: str, name: str) -> None:
        collection = f"{CNPG}/namespaces/{namespace}/backups"
        backups = [b for b in self.kubernetes.items(collection) if b["spec"]["cluster"]["name"] == name]
        failed = [b for b in backups if b.get("status", {}).get("phase") == "failed"]
        if any(b not in failed and b.get("status", {}).get("phase") != "completed" for b in backups):
            return
        if any(parse_time(b["metadata"]["creationTimestamp"]) > now() - RETRY for b in failed):
            return
        for backup in failed:
            self.kubernetes.request("DELETE", f"{collection}/{backup['metadata']['name']}", None)
        self.kubernetes.request("POST", collection, {
            "apiVersion": "postgresql.cnpg.io/v1", "kind": "Backup",
            "metadata": {"name": f"{name}-{now():%Y%m%d%H%M%S}", "namespace": namespace},
            "spec": {"cluster": {"name": name}, "method": "plugin", "pluginConfiguration": {"name": PLUGIN}},
        })

    def check_database(self, namespace: str, cluster: Object, generation: int) -> None:
        name = cluster["metadata"]["name"]
        archive = self.storage.base_backups(namespace, name, generation)
        conditions = {c["type"]: c for c in cluster.get("status", {}).get("conditions", [])}
        archiving = conditions.get("ContinuousArchiving", {})
        if conditions.get("Ready", {}).get("status") == "True" and (not archive or archive[-1] < last_due()):
            self.back_up(namespace, name)
        if archive:
            self.last[f"{namespace}/{name}"] = archive[-1]
        if archiving.get("status") == "False":
            raise Held(f"its changes are not archived: {archiving.get('message', '')[:200]}")
        born = parse_time(cluster["metadata"]["creationTimestamp"])
        if (archive[-1] if archive else born) < now() - (TOO_OLD if archive else timedelta(minutes=15)):
            raise Held(f"no base backup since {archive[-1] if archive else 'it was made'}")

    def forget_old_archives(self, namespace: str, cluster: str, current: int) -> None:
        """Barman keeps RETENTION in the archive in use. An older one goes when the next covers all of it."""
        generations = [g for g in self.storage.generations(namespace, cluster) if g <= current]
        for old, following in zip(generations, generations[1:]):
            backups = self.storage.base_backups(namespace, cluster, following)
            if backups and backups[0] < now() - RETENTION:
                self.storage.delete(namespace, self.storage.objects(namespace, f"{cluster}/{old}/"))
                print(f"{namespace}/{cluster}: deleted archive {old}", flush=True)

    def database(self, namespace: str, env: str, name: str, cluster: Object | None) -> None:
        collection = f"{BARMAN}/namespaces/{namespace}/objectstores"
        store = self.kubernetes.find(f"{collection}/{name}")
        if cluster is None:
            self.prepare_archive(namespace, name, store)
            return
        if store is None:
            following = max(self.storage.generations(namespace, name), default=0) + 1
            store = self.object_store(namespace, name, name, following, {ARCHIVE: "used"})
            self.kubernetes.put(collection, store)
        elif store["metadata"]["annotations"][ARCHIVE] != "used":
            # The restore that was asked for has begun.
            self.kubernetes.put(collection, {"metadata": {"name": name, "annotations": {
                ARCHIVE: "used", RESTORE_TO: None}}})
        if not any(p["name"] == PLUGIN for p in cluster["spec"].get("plugins", [])):
            if env == "prod":
                raise Held("no backup: its release names a chart from before backups, the next release adds them")
            return
        generation = int(store["spec"]["configuration"]["destinationPath"].rsplit("/", 1)[1])
        self.check_database(namespace, cluster, generation)
        self.forget_old_archives(namespace, name, generation)

    def remove_unused(self, namespace: str, store: Object) -> None:
        """The app left the catalog and never had a database here. Where there is an archive everything stays."""
        name = store["metadata"]["name"]
        if store["metadata"].get("annotations", {}).get(ARCHIVE) != "free" or self.storage.generations(namespace, name):
            return
        self.kubernetes.request("DELETE", f"{BARMAN}/namespaces/{namespace}/objectstores/{name}", None)
        print(f"{namespace}/{name}: its app is gone and never had a database, removed", flush=True)

    def tenant(self, namespace: Object) -> None:
        name = namespace["metadata"]["name"]
        env = namespace["metadata"]["labels"]["platform.bnidp.io/env"]
        self.ensure_access(name, True, {})
        if self.kubernetes.find(BARMAN) is None:
            return
        clusters = {c["metadata"]["name"]: c for c in self.kubernetes.items(f"{CNPG}/namespaces/{name}/clusters")}
        apps = namespace["metadata"]["annotations"]["platform.bnidp.io/apps"]
        for app in filter(None, apps.split(",")):
            database = f"{app}-db"
            self.guard(f"{name}/{database}", self.database, name, env, database, clusters.get(database))
        for store in self.kubernetes.items(f"{BARMAN}/namespaces/{name}/objectstores"):
            database = store["metadata"]["name"]
            if database.removesuffix("-db") not in apps.split(",") and database not in clusters:
                self.guard(f"{name}/{database}", self.remove_unused, name, store)

    def platform_database(self, namespace: str, name: str) -> None:
        # The key its application encrypts with, always the same: what comes back from a backup must be readable.
        data_key = self.storage.encryption_key(f"{namespace}/data-key").hex()
        self.ensure_access(namespace, True, {"data-key": data_key})
        if self.kubernetes.find(BARMAN) is None:
            return
        clusters = {c["metadata"]["name"]: c for c in self.kubernetes.items(f"{CNPG}/namespaces/{namespace}/clusters")}
        self.database(namespace, "prod", name, clusters.get(name))

    # --- OpenBao and Kanidm

    def server(self, namespace: str, pod: str) -> None:
        self.ensure_access(namespace, False, {})
        snapshots = sorted(self.storage.objects(namespace, "snapshots/"), key=lambda s: s["Key"])
        old = [s for s in snapshots[:-KEEP_SNAPSHOTS] if s["LastModified"] < now() - RETENTION]
        self.storage.delete(namespace, old)
        last = snapshots[-1]["LastModified"] if snapshots else None
        if last is not None:
            self.last[namespace] = last
        path = f"/api/v1/namespaces/{namespace}/pods/{pod}"
        running = self.kubernetes.find(path)
        if running is None or "startTime" not in running.get("status", {}):
            return
        started = parse_time(running["status"]["startTime"])
        ready = any(c["type"] == "Ready" and c["status"] == "True" for c in running["status"].get("conditions", []))
        if (last is None or last < last_due()) and ready and started < now() - RETRY:
            print(f"{namespace}: restarting {pod}, it is copied while it does not run", flush=True)
            self.kubernetes.request("DELETE", path, None)
        if (last or started) < now() - (TOO_OLD if last else timedelta(minutes=15)):
            raise Held(f"no snapshot since {last or 'it started'}")

    # --- the loop

    def guard(self, what: str, work: Any, *arguments: Any) -> None:
        """One team's trouble must not stop the backups of the others: it is shown, and tried again."""
        try:
            work(*arguments)
        except (Held, urllib.error.URLError, TimeoutError, ClientError, BotoCoreError, ValueError, KeyError) as error:
            self.problems[what] = f"{type(error).__name__ if not isinstance(error, Held) else ''} {error}".strip()

    def round(self) -> None:
        self.problems, self.last = {}, {}
        self.storage.s3.list_buckets()
        for server in filter(None, os.environ["SERVERS"].split(",")):
            self.guard(server.split("/")[0], self.server, *server.split("/"))
        for database in filter(None, os.environ["DATABASES"].split(",")):
            self.guard(database, self.platform_database, *database.split("/"))
        selector = urllib.request.quote(os.environ["TENANTS"])
        for namespace in self.kubernetes.items(f"/api/v1/namespaces?labelSelector={selector}"):
            self.guard(namespace["metadata"]["name"], self.tenant, namespace)
        for what, problem in self.problems.items():
            print(f"PROBLEM {what}: {problem}", flush=True)

    def report(self) -> None:
        backups = [f"{name}: last backup {at:%Y-%m-%d %H:%M} UTC" for name, at in sorted(self.last.items())]
        problems = [f"{name}: {problem}" for name, problem in sorted(self.problems.items())]
        self.kubernetes.put(f"/api/v1/namespaces/{os.environ['NAMESPACE']}/configmaps", {
            "apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "status"},
            "data": {"checked": f"{now():%Y-%m-%dT%H:%M:%SZ}", "backups": "\n".join(backups),
                     "problems": "\n".join(problems)},
        })

    def run(self) -> None:
        while True:
            try:
                self.round()
                self.finished = time.time()
            except (urllib.error.URLError, TimeoutError, ClientError, BotoCoreError) as error:
                self.problems = {"storage": f"{type(error).__name__} {error}"}
                print(f"PROBLEM storage: {error}", flush=True)
            try:
                self.report()
            except (urllib.error.URLError, TimeoutError) as error:
                print(f"PROBLEM report: {error}", flush=True)
            time.sleep(INTERVAL)

    def metrics(self) -> str:
        lines = [f'backup_last_success_timestamp_seconds{{name="{name}"}} {at.timestamp():.0f}'
                 for name, at in self.last.copy().items()]
        lines += [f'backup_problem{{name="{name}"}} 1' for name in self.problems.copy()]
        return "\n".join([*lines, f"backup_checked_timestamp_seconds {self.finished:.0f}", ""])


def serve(keeper: Keeper) -> None:
    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            healthy = time.time() - keeper.finished < 10 * INTERVAL
            self.send_response(200 if self.path == "/metrics" or healthy else 503)
            self.end_headers()
            self.wfile.write(keeper.metrics().encode())

        def log_message(self, format: str, *args: Any) -> None:
            """Requests of the kubelet and the scraper are not worth a line."""

    http.server.ThreadingHTTPServer(("", 8080), Handler).serve_forever()


def show_source(namespace: str, cluster: str, target: str) -> None:
    """For mise run db:restore and db:copy: the archive that has a time."""
    try:
        source = Keeper().source_for(namespace, cluster, target)
    except Held as error:
        raise SystemExit(str(error)) from error
    if source is None:
        raise SystemExit(f"{namespace}/{cluster} has no archive")
    print(source)


def forget(namespace: str, what: str) -> None:
    """Delete every backup of a database, or the snapshots of a server, so that the next one starts empty."""
    keeper = Keeper()
    if what != "snapshots" and any(c["metadata"]["name"] == what
                                   for c in keeper.kubernetes.items(f"{CNPG}/namespaces/{namespace}/clusters")):
        raise SystemExit(f"{namespace}/{what} exists: delete the database first")
    objects = keeper.storage.objects(namespace, f"{what}/")
    keeper.storage.delete(namespace, objects)
    print(f"deleted {len(objects)} objects")


if __name__ == "__main__":
    if sys.argv[1:2] == ["source"]:
        show_source(*sys.argv[2:])
    elif sys.argv[1:2] == ["forget"]:
        forget(*sys.argv[2:])
    else:
        started = Keeper()
        threading.Thread(target=started.run, daemon=True).start()
        serve(started)
