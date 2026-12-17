"""Measure exact token sequence coverage against a user-supplied source ZIP."""

import argparse
from pathlib import Path
import re
import zipfile

ROOT = Path(__file__).resolve().parents[1]
EXT = {".py", ".go", ".swift", ".rs", ".c", ".h", ".cpp", ".m", ".js", ".ts",
       ".html", ".css", ".ps1", ".sh", ".cmd", ".cs", ".jsx", ".tsx", ".java"}
TOKEN = re.compile(r"\w+|[^\s\w]", re.UNICODE)


def tokenize(raw):
    return TOKEN.findall(raw.decode("utf-8", errors="replace").casefold())


def sequences(tokens, width):
    for i in range(len(tokens) - width + 1):
        yield i, tuple(tokens[i:i + width])


def measure(source, width):
    files = [p for p in ROOT.rglob("*") if p.suffix.lower() in EXT and
             not set(p.relative_to(ROOT).parts) & {".git", "dist", "node_modules", ".venv"}]
    index, coverage = {}, {}
    for path in sorted(files):
        tokens = tokenize(path.read_bytes())
        coverage[path] = bytearray(len(tokens))
        for i, seq in sequences(tokens, width):
            index.setdefault(seq, []).append((path, i))
    count = 0
    with zipfile.ZipFile(source) as archive:
        for item in archive.infolist():
            if Path(item.filename).suffix.lower() not in EXT or item.is_dir():
                continue
            count += 1
            for _, seq in sequences(tokenize(archive.read(item)), width):
                for path, i in index.pop(seq, ()):
                    coverage[path][i:i + width] = bytes([1]) * width
    if not count:
        raise ValueError("No comparison sources found")
    print(f"Reference files {count}, minimum consecutive tokens {width}")
    totals = []
    for label, subset in (("Application", [p for p in files if not p.name.endswith("_test.go")
                                           and p.parent.name != "tools"]), ("All source", files)):
        matched = sum(sum(coverage[p]) for p in subset)
        size = sum(len(coverage[p]) for p in subset)
        totals.append(100 * matched / size)
        print(f"{label} ({len(subset)} files) {matched}/{size} = {totals[-1]:.3f}%")
    return max(totals)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("archive", type=Path)
    cli.add_argument("--width", type=int, default=12, choices=range(4, 65))
    opts = cli.parse_args()
    raise SystemExit(int(measure(opts.archive, opts.width) > 15))
