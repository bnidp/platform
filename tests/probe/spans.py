"""Sends spans from the container this runs in, as an app does: spans.py <URL> [<header>: <value>]... with OTLP in JSON on
stdin. Prints the status."""

import sys
import urllib.error
import urllib.request

url, *headers = sys.argv[1:]
request = urllib.request.Request(url, sys.stdin.buffer.read(), {"Content-Type": "application/json"} | dict(h.split(": ", 1) for h in headers))
try:
    with urllib.request.urlopen(request, timeout=20) as answer:
        print(answer.status)
except urllib.error.HTTPError as error:
    print(error.code)
