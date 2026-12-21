"""Build OpenDive for Windows x64 using only Go and the Python standard library."""

import hashlib
import os
import sys
from pathlib import Path
from struct import pack, pack_into
import subprocess
import xml.etree.ElementTree as ET
import zipfile
import zlib

ROOT = Path(__file__).resolve().parent.parent
ISLAND = __name__ == "__main__" and sys.argv[1:] == ["--island"]
STITCH = __name__ == "__main__" and sys.argv[1:] == ["--stitch"]
AUTO = __name__ == "__main__" and sys.argv[1:] == ["--auto"]
VOICE = AUTO or __name__ == "__main__" and sys.argv[1:] == ["--voice"]
NAME = "OpenDiveSession" if AUTO else "OpenDiveVoice" if VOICE else "OpenDiveStitch" if STITCH else "OpenDiveIsland" if ISLAND else "OpenDive"
DIST = ROOT / "dist" / ("auto" if AUTO else "voice" if VOICE else "stitch" if STITCH else "island" if ISLAND else "")
MANIFEST = (ROOT / "tools/windows.manifest").read_text(encoding="utf-8").encode()
VERSION = ET.fromstring(MANIFEST).find("{*}assemblyIdentity").attrib["version"]


def logo(x, y):
    """Sample the folded arrow and rounded gradient tile in web/logo.svg."""
    dx = abs(x - 32)
    if max(0, dx - 13) ** 2 + max(0, abs(y - 32) - 13) ** 2 > 18 ** 2:
        return None
    d = 20 - dx
    if d >= 0 and 0.45 * d <= y - 18 <= 1.5 * d:
        if 0.6 * d <= y - 18 <= 0.85 * d:
            return (66, 91, 239)
        if x < 32 and y - 18 >= 0.85 * d:
            return (179, 216, 255)
        return (255, 255, 255)
    f = min(1, (0.8 * (x - 1) + (y - 1)) / (62 * 1.64))
    return (98 - 46 * f, 141 - 68 * f, 255 - 21 * f)


def icon(size):
    """Encode a 32-bit antialiased PNG for an RT_ICON entry."""
    def chunk(tag, data):
        return pack(">I", len(data)) + tag + data + pack(">I", zlib.crc32(tag + data))

    offsets = (0.125, 0.375, 0.625, 0.875) if size < 96 else (0.25, 0.75)
    raw = bytearray()
    for y in range(size):
        raw.append(0)  # PNG scanline filter
        for x in range(size):
            samples = [color for u in offsets for v in offsets
                       if (color := logo((x + u) * 64 / size, (y + v) * 64 / size))]
            raw.extend([round(sum(c) / len(samples)) for c in zip(*samples)]
                       or [0, 0, 0])
            raw.append(round(len(samples) * 255 / len(offsets) ** 2))
    header = pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b""))


def align(data):
    return data + bytes(-len(data) % 4)


def version_info():
    def block(key, value=b"", children=(), text=True):
        if isinstance(value, str):
            value = (value + "\0").encode("utf-16le")
        length = len(value) // (2 if text else 1)
        data = align(pack("<HHH", 0, length, int(text)) + (key + "\0").encode("utf-16le"))
        data += value
        for child in children:
            data = align(data) + child
        return pack("<H", len(data)) + data[2:]

    a, b, c, d = map(int, VERSION.split("."))
    pair = ((a << 16) | b, (c << 16) | d)
    fixed = pack("<13I", 0xFEEF04BD, 0x10000, *pair, *pair, 63, 0, 0x40004, 1, 0, 0, 0)
    strings = {
        "CompanyName": "OpenDive",
        "FileDescription": "OpenDive Session" if AUTO else "OpenDive Voice" if VOICE else "OpenDive Stitch Island" if STITCH else "OpenDive Island" if ISLAND else "OpenDive desktop assistant",
        "FileVersion": VERSION,
        "InternalName": NAME,
        "OriginalFilename": f"{NAME}.exe",
        "ProductName": "OpenDive",
        "ProductVersion": VERSION,
    }
    table = block("040904B0", children=[block(k, v) for k, v in strings.items()])
    locale = block("Translation", pack("<HH", 0x409, 1200), text=False)
    return block("VS_VERSION_INFO", fixed, [
        block("StringFileInfo", children=[table]),
        block("VarFileInfo", children=[locale]),
    ], text=False)


def resources():
    sizes = (16, 24, 32, 48, 64, 128, 256)
    group = pack("<HHH", 0, 1, len(sizes))
    images = {}
    for number, size in enumerate(sizes, 1):
        images[number] = icon(size)
        group += pack("<BBBBHHIH", size % 256, size % 256, 0, 0, 1, 32,
                      len(images[number]), number)
    return {3: images, 14: {1: group}, 16: {1: version_info()}, 24: {1: MANIFEST}}


def coff():
    """Build a single .rsrc COFF object for Go's internal Windows linker."""
    data = bytearray()
    relocations = []

    def directory(entries):
        # Reserve directory entries before appending their children.
        start = len(data)
        data.extend(pack("<IIHHHH", 0, 0, 0, 0, 0, len(entries)))
        data.extend(bytes(8 * len(entries)))
        for i, (key, value) in enumerate(sorted(entries.items())):
            if isinstance(value, dict):
                target = 0x80000000 | directory(value)
            else:
                target = len(data)
                # IMAGE_REL_AMD64_ADDR32NB resolves this section-relative address.
                relocations.append(pack("<IIH", target, 0, 3))
                data.extend(pack("<IIII", target + 16, len(value), 0, 0))
                data.extend(align(value))
            pack_into("<II", data, start + 16 + 8 * i, key, target)
        return start

    directory({kind: {i: {0x409: payload} for i, payload in items.items()}
               for kind, items in resources().items()})
    relocs = b"".join(relocations)
    header = pack("<HHIIIHH", 0x8664, 1, 0, 60 + len(data) + len(relocs), 1, 0, 0)
    section = pack("<8sIIIIIIHHI", b".rsrc", 0, 0, len(data), 60, 60 + len(data),
                   0, len(relocations), 0, 0x40300040)
    symbol = pack("<8sIhHBBI", b".rsrc", 0, 1, 0, 3, 0, 4)
    return header + section + data + relocs + symbol


def voice_files():
    cache = ROOT / "dist" / "voice-cache"
    runtime = cache / "whisper-bin-x64.zip"
    model = cache / "ggml-base.en-q5_1.bin"
    for path, digest in [
        (runtime, "ecca07b277d943e9b9f4712856a144b857271a6b333104e511e1988e80db582b"),
        (model, "4baf70dd0d7c4247ba2b81fafd9c01005ac77c2f9ef064e00dcf195d0e2fdd2f"),
    ]:
        if not path.is_file() or hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            raise ValueError(f"Missing or incorrect {path}. See README.md for pinned downloads.")
    folder = DIST / "whisper"
    folder.mkdir(exist_ok=True)
    files = []
    with zipfile.ZipFile(runtime) as archive:
        names = ["whisper-cli.exe", "whisper.dll", "ggml.dll", "ggml-base.dll"]
        names.extend(sorted(n.split("/")[1] for n in archive.namelist()
                            if n.startswith("Release/ggml-cpu-") and n.endswith(".dll") and n.count("/") == 1))
        for name in names:
            target = folder / name
            target.write_bytes(archive.read("Release/" + name))
            files.append(target)
    for source in [model, *sorted((ROOT / "tools" / "licenses").glob("whisper*.txt"))]:
        target = folder / source.name
        target.write_bytes(source.read_bytes())
        files.append(target)
    return files


def main():
    DIST.mkdir(parents=True, exist_ok=True)
    exe = DIST / f"{NAME}.exe"
    obj = ROOT / "opendive_windows_amd64.syso"
    env = dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0", GOAMD64="v1")
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], cwd=ROOT, text=True).strip())
    resource_bytes = coff()
    with obj.open("xb") as output:
        output.write(resource_bytes)
    try:
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false",
                        "-ldflags", "-s -w -H=windowsgui" + (" -X main.bundledWhisper=yes" if VOICE else "") + (" -X main.autoSetup=yes" if AUTO else ""), "-o", exe, "."],
                       cwd=ROOT, env=env, check=True)
    finally:
        obj.unlink()
    files = [exe]
    notices = (ROOT / "frontend" / "NOTICE.txt").read_bytes().replace(b"\r\n", b"\n")
    license_data = (goroot / "LICENSE").read_bytes().replace(b"\r\n", b"\n") + b"\n" + notices
    for source, name in [(goroot / "LICENSE", "Go-LICENSE.txt"), (ROOT / "README.md", "README.md")]:
        path = DIST / name
        path.write_bytes(license_data if name == "Go-LICENSE.txt" else source.read_bytes().replace(b"\r\n", b"\n"))
        files.append(path)
    if VOICE:
        files.extend(voice_files())
    hashes = "".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.relative_to(DIST).as_posix()}\n" for p in files)
    checksums = DIST / "SHA256SUMS.txt"
    checksums.write_bytes(hashes.encode())
    archive = DIST / f"{NAME}-Windows-x64.zip"
    with zipfile.ZipFile(archive, "w") as bundle:
        for path in [*files, checksums]:
            entry = zipfile.ZipInfo(path.relative_to(DIST).as_posix(), (2026, 1, 1, 0, 0, 0))
            entry.create_system = 0
            entry.external_attr = 0x20
            bundle.writestr(entry, path.read_bytes(), zipfile.ZIP_DEFLATED, compresslevel=9)
    with zipfile.ZipFile(archive) as bundle:
        for name, source in [("README.md", ROOT / "README.md"), ("Go-LICENSE.txt", goroot / "LICENSE")]:
            expected = license_data if name == "Go-LICENSE.txt" else source.read_bytes().replace(b"\r\n", b"\n")
            if bundle.read(name) != expected:
                raise ValueError(f"Packaged {name} differs from source")
    print(hashes, end="")
    print(f"{hashlib.sha256(archive.read_bytes()).hexdigest()}  {archive.name}")


if __name__ == "__main__":
    main()
