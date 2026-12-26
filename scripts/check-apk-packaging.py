#!/usr/bin/env python3
"""Check real APK native-library packaging and report downloadable sizes."""

import json
import os
from pathlib import Path
import subprocess
import sys
import xml.etree.ElementTree as ET
import zipfile

ANDROID = "{http://schemas.android.com/apk/res/android}"
sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
if not sdk or len(sys.argv) < 2:
    sys.exit("usage: ANDROID_HOME=<sdk> check-apk-packaging.py <apk>...")
analyzer = Path(sdk) / "cmdline-tools/latest/bin/apkanalyzer"
reports = []
for name in sys.argv[1:]:
    apk = Path(name)
    with zipfile.ZipFile(apk) as archive:
        libraries = [f for f in archive.infolist() if f.filename.startswith("lib/") and f.filename.endswith(".so")]
        if not libraries or not any(f.filename.endswith("/libgojni.so") for f in libraries):
            sys.exit(f"{apk}: no gomobile JNI library")
        if any(f.compress_type != zipfile.ZIP_DEFLATED for f in libraries):
            sys.exit(f"{apk}: native libraries must be compressed")
    manifest = ET.fromstring(subprocess.check_output([str(analyzer), "manifest", "print", str(apk)], text=True))
    app = manifest.find("application")
    # The platform default is extraction when the attribute is omitted.
    extract = app.get(ANDROID + "extractNativeLibs", "true") if app is not None else "false"
    if extract != "true":
        sys.exit(f"{apk}: compressed libraries require extractNativeLibs=true")
    sdk_node = manifest.find("uses-sdk")
    reports.append({
        "apk": apk.name,
        "bytes": apk.stat().st_size,
        "MiB": round(apk.stat().st_size / 1048576, 2),
        "min_sdk": sdk_node.get(ANDROID + "minSdkVersion") if sdk_node is not None else None,
        "extract_native_libs": extract,
        "native_bytes": sum(f.file_size for f in libraries),
        "compressed_native_bytes": sum(f.compress_size for f in libraries),
    })
print(json.dumps(reports, indent=2))
