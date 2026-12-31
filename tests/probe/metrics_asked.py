"""Prints the names of the metrics that files ask for, one per line with the file: metrics_asked.py <file>...

It reads the dashboards of Grafana (JSON), the rules of vmalert and the analysis of a canary (YAML), and the queries of
the bridge (raw strings of Go).
"""

import json
import re
import sys
from collections.abc import Iterator
from pathlib import Path
from typing import Any

WORDS = {"and", "or", "unless", "bool", "offset", "default", "if", "ifnot", "inf", "nan"}
GROUPING = r"\b(by|without|on|ignoring|group_left|group_right)\s*\([^)]*\)"


def spelled_out(pattern: str) -> list[str]:
    """The names that a pattern like trivy_(scan_failed|image_.+) stands for, without those that are no fixed names."""
    group = re.search(r"\(([^()]*)\)", pattern)
    if group:
        return [name for choice in group[1].split("|") for name in spelled_out(pattern[: group.start()] + choice + pattern[group.end() :])]
    return [name for name in pattern.split("|") if re.fullmatch(r"[a-zA-Z_:][a-zA-Z0-9_:]*", name)]


def metrics(query: str) -> Iterator[str]:
    for pattern in re.findall(r'__name__=~?"([^"]*)"', query):
        yield from spelled_out(pattern)
    query = re.sub(r"(?m)#.*$", " ", query)
    query = re.sub(r'"(\\.|[^"\\])*"', '""', query)
    query = re.sub(r"\{\{.*?\}\}", " ", query)  # Helm
    query = re.sub(r"\{[^}]*\}|\[[^\]]*\]", " ", query)
    query = re.sub(GROUPING, " ", query)
    query = re.sub(r"\$\w+", " ", query)  # Grafana's variables
    for name in re.finditer(r"(?<![\w.])[a-zA-Z_:][a-zA-Z0-9_:]*", query):
        if name[0].lower() not in WORDS and not query[name.end() :].lstrip().startswith("("):
            yield name[0]


def dashboard_queries(value: Any, source: str) -> Iterator[str]:
    if isinstance(value, dict):
        source = (value["datasource"] or {}).get("uid", source) if isinstance(value.get("datasource"), dict) else source
        for key, inner in value.items():
            # A dashboard from elsewhere has a variable for the datasource, which is of this kind only.
            if isinstance(inner, str) and (source == "metrics" or source.startswith("$")):
                variable = re.fullmatch(r"label_values\((.+),\s*\w+\)", inner.strip())
                if key == "expr":
                    yield inner
                elif key == "query" and variable:
                    yield variable[1]
            else:
                yield from dashboard_queries(inner, source)
    elif isinstance(value, list):
        for inner in value:
            yield from dashboard_queries(inner, source)


def yaml_queries(text: str) -> Iterator[str]:
    """What is after `expr:` or `query:`, on the line or in the block below it."""
    for found in re.finditer(r"(?m)^( *)(?:- )?(?:expr|query): (\|-?\n((?:\1 +.*\n|\n)+)|.*)", text):
        yield found[3] or found[2]


def go_queries(text: str) -> Iterator[str]:
    """Raw strings with a selector. In front of it is the metric; capitals in it are the bridge's placeholders."""
    for raw in text.split("`")[1::2]:
        yield from re.findall(r"[a-zA-Z_:][a-zA-Z0-9_:]*(?=\{)|\{__name__=[^}]*\}", raw)


def queries(file: Path) -> Iterator[str]:
    text = file.read_text()
    if file.suffix == ".json":
        return dashboard_queries(json.loads(text), "")
    return go_queries(text) if file.suffix == ".go" else yaml_queries(text)


def main() -> None:
    for file in map(Path, sys.argv[1:]):
        found = sorted({name for query in queries(file) for name in metrics(query)})
        if not found:
            sys.exit(f"{file}: no query found")
        for name in found:
            print(name, file)


if __name__ == "__main__":
    main()
