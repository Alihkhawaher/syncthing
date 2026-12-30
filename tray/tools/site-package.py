"""The signed setup program of a release, made ready for https://technlov.com/applications/technlov-sync.

    python tray/tools/site-package.py v2.2.0-win.1    from bin/release/<version>/: checks the setup and writes
                                                      bin/site/TechnlovSync-Setup-<version>.exe and technlov-sync-app.json
    python tray/tools/site-package.py FILE            only the check: nothing of the PC it was built on may be in it

technlov3's scripts/publish-app.py puts the two files on the website and refuses a file that isn't signed. The page links to
the source of that very version on GitHub (the tag), so release there first.
"""
import datetime
import hashlib
import io
import json
import os
import re
import shutil
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent.parent
PROGRAMS = {"sttray.exe", "syncthing.exe"}


def programs(data):
    """The setup itself and the two programs in the zip inside it."""
    yield "the setup", data
    start = -1
    while (start := data.find(b"PK\x03\x04", start + 1)) >= 0:
        end = data.find(b"PK\x05\x06", start)
        if end < 0:
            break
        try:
            with zipfile.ZipFile(io.BytesIO(data[start:end + 22])) as z:
                if set(z.namelist()) == PROGRAMS and z.testzip() is None:
                    for n in z.namelist():
                        yield n, z.read(n)
                    return
        except zipfile.BadZipFile:
            continue
    sys.exit("Refused: the two programs aren't in the setup.")


def private():
    """Texts that would name this PC, its user or its folders."""
    words = [str(ROOT), str(Path.home()), "\\Users\\" + os.environ["USERNAME"] + "\\", os.environ["COMPUTERNAME"]]
    words += [w.replace("\\", "/") for w in words]
    return {e for w in words for e in (w.lower().encode(), w.lower().encode("utf-16-le"))}


def check(exe):
    data = exe.read_bytes()
    found = [f"{e!r} in {name}" for name, part in programs(data) for low in [part.lower()] for e in private() if e in low]
    if found:
        sys.exit(f"Refused, private text in {exe}: {', '.join(found[:5])}")
    print(f"Nothing of this PC in {exe.name} or the two programs in it")
    return data


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    if Path(sys.argv[1]).is_file():
        check(Path(sys.argv[1]))
        return
    m = re.fullmatch(r"v(\d+\.\d+\.\d+-win\.\d+)", sys.argv[1])
    if not m:
        sys.exit(f"Not a file or a version such as v2.2.0-win.1: {sys.argv[1]}")
    made = ROOT / "bin/release" / sys.argv[1] / f"TechnlovSync-Setup-{sys.argv[1]}.exe"
    data = check(made)
    out = ROOT / "bin/site"
    out.mkdir(parents=True, exist_ok=True)
    exe = out / f"TechnlovSync-Setup-{m[1]}.exe"
    shutil.copyfile(made, exe)
    about = {"version": m[1], "file": exe.name, "sha256": hashlib.sha256(data).hexdigest(), "size": len(data),
             "built_at": datetime.datetime.fromtimestamp(made.stat().st_mtime, datetime.timezone.utc).isoformat(timespec="seconds")}
    (out / "technlov-sync-app.json").write_text(json.dumps(about, indent=2) + "\n", encoding="utf-8")
    print(f"{exe}\n{about['size'] / 1048576:.1f} MB, SHA-256 {about['sha256']}")


if __name__ == "__main__":
    main()
