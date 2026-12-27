#!/usr/bin/env python3
"""Regenerate the `list2cmdline` field of testdata/list2cmdline.json.

The fixture is the conformance anchor for internal/winquote. Each entry stores an argv vector
and the command line that **CPython's** `subprocess.list2cmdline` renders for it - a second,
independent implementation of the same CommandLineToArgvW convention, maintained by people who
have to stay byte-compatible with the Windows C runtime. The Go test decodes both renderings
with its own parser and asserts our output round-trips; it also asserts the fixture still
contains the vectors where CPython's rendering does *not* round-trip (arguments containing
newlines), because those are the documented reason wexec quotes more strictly.

    python3 testdata/gen_list2cmdline.py             # rewrite the fixture in place
    python3 testdata/gen_list2cmdline.py --check     # exit 1 if stale
    go test ./internal/winquote/ -run TestGoldenAgainstCPython

Adding a vector: append `{"argv": [...], "list2cmdline": ""}` to the array, then run this
script - it fills in the rendering. Do not delete vectors (see the assertion above).

The committed fixture came from Python 3.12; the `source` header records whichever interpreter
last ran this script, which is why the output is compared rather than trusted.
"""

import json
import subprocess
import sys
from pathlib import Path

FIXTURE = Path(__file__).resolve().parent / "list2cmdline.json"


def regenerate(doc):
    out = dict(doc)
    out["source"] = "CPython %d.%d subprocess.list2cmdline" % sys.version_info[:2]
    vectors = []
    for entry in doc["vectors"]:
        argv = entry["argv"]
        rendered = subprocess.list2cmdline(argv)
        if "list2cmdline" in entry and entry["list2cmdline"] and entry["list2cmdline"] != rendered:
            print("CHANGED argv=%r\n  stored: %r\n  python: %r" % (argv, entry["list2cmdline"], rendered),
                  file=sys.stderr)
        vectors.append({"argv": argv, "list2cmdline": rendered})
    out["vectors"] = vectors
    return out


def main():
    committed = json.loads(FIXTURE.read_text(encoding="utf-8"))
    regen = regenerate(committed)
    if "--check" in sys.argv:
        # Compare vectors only: the `source` header records whichever interpreter last ran this
        # script, so CI on another CPython minor version would otherwise report a byte diff that
        # says nothing about quoting behaviour. The vectors are the contract.
        if regen["vectors"] != committed["vectors"]:
            print("fixture vectors do not match this interpreter; run: "
                  "python3 testdata/gen_list2cmdline.py", file=sys.stderr)
            return 1
        print("fixture matches this interpreter (%s)" % sys.version.split()[0])
        return 0
    FIXTURE.write_text(json.dumps(regen, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print("wrote %s: %d vectors, source=%s" % (FIXTURE.name, len(regen["vectors"]),
                                               "CPython %d.%d" % sys.version_info[:2]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
