"""Record and verify completion of a bounded packet capture pipeline."""
import argparse
import hashlib
import json
import pathlib
import time


def write(directory, filter_status, complete):
    directory = pathlib.Path(directory).resolve()
    packet = directory / "headers.pcapng"
    receipt = {
        "directory": str(directory),
        "started": float((directory / "capture-started").read_text()),
        "finished": time.time(),
        "filter_status": filter_status,
        "complete": complete and filter_status == 0,
        "sha256": hashlib.sha256(packet.read_bytes()).hexdigest(),
    }
    (directory / "completion.json").write_text(json.dumps(receipt) + "\n")
    return receipt["complete"]


def verify(packet, report):
    packet = pathlib.Path(packet).resolve()
    receipt = json.loads((packet.parent / "completion.json").read_text())
    if (not receipt["complete"] or receipt["filter_status"] != 0
            or receipt["directory"] != str(packet.parent)
            or pathlib.Path(report["capture"]).resolve() != packet.parent
            or receipt["sha256"] != hashlib.sha256(packet.read_bytes()).hexdigest()
            or not receipt["started"] <= report["start"] <= report["end"] <= receipt["finished"]):
        raise ValueError("Capture pipeline did not complete for this trial")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("directory")
    parser.add_argument("--filter-status", type=int, required=True)
    parser.add_argument("--complete", action="store_true")
    args = parser.parse_args()
    raise SystemExit(0 if write(args.directory, args.filter_status, args.complete) else 1)
