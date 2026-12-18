"""Gate CodeQL results locally as well as publishing them to code scanning."""
import json
import sys
from pathlib import Path


def check(directory):
    runs = 0
    blocked = 0
    for report in Path(directory).rglob("*.sarif"):
        for run in json.loads(report.read_text(encoding="utf-8"))["runs"]:
            runs += 1
            tool = run["tool"]
            scores = {}
            for component in [tool["driver"], *tool.get("extensions", [])]:
                for rule in component.get("rules", []):
                    score = rule.get("properties", {}).get("security-severity")
                    if score is not None:
                        scores[rule["id"]] = float(score)
            for result in run["results"]:
                rule = result["ruleId"]
                if scores.get(rule, 0) >= 7 or result.get("level") == "error":
                    blocked += 1
                    print(f"Blocking finding in {report.name} for {rule}")
    if not runs:
        raise SystemExit("CodeQL produced no analysis results")
    if blocked:
        raise SystemExit(f"{blocked} findings require review")
    print(f"Checked {runs} CodeQL analyses")


if __name__ == "__main__":
    check(sys.argv[1])
