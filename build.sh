#!/bin/sh
set -eu
cd "$(dirname "$0")"
dest=dist/.bandcamp
mkdir -p "$dest"
CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat \
    go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$dest/q2-bandcamp" .
cp card/run card/q2app card/icon.png card/icon-40.png card/pane.png LICENSE NOTICES "$dest/"
python3 -I - <<'PY'
from pathlib import Path
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED

# The Q2 kernel expects EF_MIPS_NAN2008, even for soft-float Go binaries.
binary = Path("dist/.bandcamp/q2-bandcamp")
data = bytearray(binary.read_bytes())
if data[:6] != b"\x7fELF\x01\x01" or data[18:20] != b"\x08\x00":
    raise SystemExit("expected a little-endian MIPS32 binary")
data[37] |= 4
binary.write_bytes(data)
files = "q2-bandcamp q2app run icon.png icon-40.png pane.png LICENSE NOTICES"
with ZipFile("dist/bandcamp.zip", "w") as z:
    for name in files.split():
        entry = ZipInfo(".bandcamp/" + name)
        entry.external_attr = (0o100755 if name in ("run", "q2-bandcamp") else 0o100644) << 16
        z.writestr(entry, (Path("dist") / entry.filename).read_bytes(), ZIP_DEFLATED)
PY
