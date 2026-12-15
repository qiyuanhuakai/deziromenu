"""Watch an already hidden Windows launcher without sending it any messages.

Needs psutil. No menu IPC, forced trim, process launch, or installation changes.
Memory values are measurements, not universal pass thresholds.
"""

import argparse
import csv
import os
import sys
import time

import psutil


def snapshot(process):
    memory = process.memory_full_info()
    cpu = process.cpu_times()
    io = process.io_counters()
    return (
        memory.rss, memory.uss, memory.private, memory.num_page_faults,
        cpu.user + cpu.system, io.read_bytes, io.write_bytes,
    )


def watch(process, seconds):
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow([
        "elapsed_s", "working_set_MiB", "private_resident_MiB", "commit_MiB",
        "delta_faults", "delta_cpu_ms", "delta_read_bytes", "delta_write_bytes",
    ])
    started = time.monotonic()
    previous = None
    for tick in range(seconds + 1):
        time.sleep(max(0, started + tick - time.monotonic()))
        if not process.is_running():
            raise SystemExit("The original launcher exited. Stopping measurement.")
        current = snapshot(process)
        last = previous or current
        writer.writerow([
            round(time.monotonic() - started, 3),
            *(round(value / 1048576, 3) for value in current[:3]),
            (current[3] - last[3]) % (1 << 32),
            round((current[4] - last[4]) * 1000, 3),
            current[5] - last[5], current[6] - last[6],
        ])
        sys.stdout.flush()
        previous = current


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", type=int, required=True)
    parser.add_argument("--seconds", type=int, default=360)
    args = parser.parse_args()
    if os.name != "nt" or args.pid <= 0 or args.seconds < 1:
        parser.error("Run on Windows with a positive launcher PID and duration.")
    try:
        process = psutil.Process(args.pid)
        if process.name().lower() != "deziromenu.exe":
            parser.error("Select the deziromenu.exe launcher, not a worker.")
        watch(process, args.seconds)
    except psutil.Error as error:
        raise SystemExit(f"Could not sample launcher: {error}") from error


if __name__ == "__main__":
    main()
