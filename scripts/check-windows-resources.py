#!/usr/bin/env python3
"""Check generated Windows artifacts, not just their resource input files."""

import json
from pathlib import Path
import re
import struct
import sys


def check(exe, resource_json, version, kind, arch):
    data = Path(exe).read_bytes()
    assert data[:2] == b"MZ", "missing DOS header"
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    assert data[pe:pe + 4] == b"PE\0\0", "missing PE header"
    machine = struct.unpack_from("<H", data, pe + 4)[0]
    assert machine == {"amd64": 0x8664, "arm64": 0xAA64}[arch], "wrong architecture"
    opt = pe + 24
    assert struct.unpack_from("<H", data, opt)[0] == 0x20B, "expected PE32+"
    assert struct.unpack_from("<H", data, opt + 68)[0] == {"gui": 2, "cli": 3}[kind], "wrong subsystem"
    rva, size = struct.unpack_from("<II", data, opt + 112 + 2 * 8)
    assert rva and size, "missing PE resource directory"

    path = Path(resource_json)
    resources = json.loads(path.read_text())

    def entries(name):
        return [value for languages in resources[name].values() for value in languages.values()]

    match = re.match(r"^v?(\d+)\.(\d+)\.(\d+)(?:\.(\d+))?", version)
    assert match, "use a semantic VERSION for resource verification"
    numeric = ".".join(str(int(x or 0)) for x in match.groups())
    versions = entries("RT_VERSION")
    assert versions, "missing version resource"
    expected = {
        "ProductName": "Linker",
        "FileDescription": "Linker" if kind == "gui" else "Linker CLI",
        "InternalName": "Linker",
        "OriginalFilename": "Linker.exe" if kind == "gui" else "linker.exe",
        "LegalCopyright": "GPL-3.0-or-later",
        "FileVersion": version,
        "ProductVersion": version,
    }
    for value in versions:
        assert value["fixed"]["file_version"] == numeric, "wrong numeric file version"
        assert value["fixed"]["product_version"] == numeric, "wrong numeric product version"
        assert value["info"], "missing version strings"
        for strings in value["info"].values():
            for key, wanted in expected.items():
                assert strings.get(key) == wanted, f"wrong {key}: {strings.get(key)!r}"

    icons = entries("RT_GROUP_ICON")
    assert icons, "missing icon group"
    if kind == "gui":
        assert "#3" in resources["RT_GROUP_ICON"], "Wails loads window icon resource #3"
    for filename in icons:
        icon = (path.parent / filename).read_bytes()
        reserved, image_type, count = struct.unpack_from("<HHH", icon)
        assert reserved == 0 and image_type == 1 and count, "invalid ICO header"
        sizes = {
            tuple(n or 256 for n in struct.unpack_from("<BB", icon, 6 + i * 16))
            for i in range(count)
        }
        assert sizes == {(16, 16), (20, 20), (24, 24), (32, 32), (40, 40), (48, 48), (64, 64), (256, 256)}, sizes

    manifests = entries("RT_MANIFEST")
    assert manifests, "missing manifest"
    for manifest in manifests:
        assert manifest.get("execution-level", "") in ("", "as invoker"), "unexpected elevation"
        assert not manifest.get("auto-elevate") and not manifest.get("ui-access")
        if kind == "gui":
            assert manifest["dpi-awareness"] == "per monitor v2"
            assert manifest["use-common-controls-v6"]
        else:
            assert manifest["dpi-awareness"] == "system"
            assert not manifest["use-common-controls-v6"]
    print(f"Verified {arch} {kind}: PE, icons, manifest and VERSION={version}")


if __name__ == "__main__":
    if len(sys.argv) != 6:
        sys.exit("usage: check-windows-resources.py EXE EXTRACTED_JSON VERSION gui|cli amd64|arm64")
    check(*sys.argv[1:])
