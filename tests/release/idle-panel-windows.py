"""Sample a hidden Windows launcher, private daemons or SeekFS workers.

Needs psutil. Reads counters only, with no IPC, forced trim or process launch.
Repeat --pid to compare processes over the same period. An inaccessible
private working set or I/O counter is left blank, never substituted with zero.
"""

import argparse
import csv
import ctypes
from ctypes import wintypes
import os
import sys
import time

import psutil


def optional(read):
    try:
        return read()
    except psutil.AccessDenied:
        return None


def delta(current, previous):
    if current is None or previous is None:
        return ""
    return current - previous


def mib(value):
    return round(value / 1048576, 3) if value is not None else ""


class Counters:
    def __init__(self, process, kernel):
        self.process = process
        self.kernel = kernel
        self.previous = None
        # PROCESS_QUERY_LIMITED_INFORMATION is sufficient for CPU cycles.
        self.handle = kernel.OpenProcess(0x1000, False, process.pid)

    def close(self):
        if self.handle:
            self.kernel.CloseHandle(self.handle)
            self.handle = None

    def read(self):
        process = self.process
        if not process.is_running():
            raise psutil.NoSuchProcess(process.pid)
        memory = process.memory_info()
        private = optional(lambda: process.memory_full_info().uss)
        cpu = process.cpu_times()
        io = optional(process.io_counters)
        cycles = ctypes.c_ulonglong()
        known = self.handle and self.kernel.QueryProcessCycleTime(self.handle, ctypes.byref(cycles))
        if not process.is_running():
            raise psutil.NoSuchProcess(process.pid)
        current = (
            memory.num_page_faults, cpu.user + cpu.system,
            io.read_bytes if io else None, io.write_bytes if io else None,
            cycles.value if known else None,
        )
        last = self.previous or current
        self.previous = current
        return [
            mib(memory.rss), mib(private), mib(memory.private),
            (current[0] - last[0]) % (1 << 32),
            round((current[1] - last[1]) * 1000, 3),
            *(delta(now, prior) for now, prior in zip(current[2:], last[2:])),
        ]


def watch(processes, seconds):
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel.QueryProcessCycleTime.argtypes = [wintypes.HANDLE, ctypes.POINTER(ctypes.c_ulonglong)]

    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow([
        "elapsed_s", "working_set_MiB", "private_resident_MiB", "commit_MiB",
        "delta_faults", "delta_cpu_ms", "delta_read_bytes", "delta_write_bytes",
        "delta_cycles", "pid", "name",
    ])
    counters = {}
    try:
        for process in processes:
            counters[process.pid] = (process.name(), Counters(process, kernel))
        started = time.monotonic()
        for tick in range(seconds + 1):
            time.sleep(max(0, started + tick - time.monotonic()))
            for pid, (name, counter) in list(counters.items()):
                try:
                    values = counter.read()
                except psutil.NoSuchProcess:
                    # Low performance mode intentionally unloads workers.
                    # Never follow a replacement or a reused PID.
                    print(f"PID {pid} exited, stopping its measurement.", file=sys.stderr)
                    counter.close()
                    del counters[pid]
                    continue
                writer.writerow([round(time.monotonic() - started, 3), *values, pid, name])
            sys.stdout.flush()
            if not counters:
                return
    finally:
        for _, counter in counters.values():
            counter.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", type=int, required=True, action="append")
    parser.add_argument("--seconds", type=int, default=360)
    args = parser.parse_args()
    if os.name != "nt" or min(args.pid) <= 0 or args.seconds < 1:
        parser.error("Run on Windows with positive PIDs and duration.")
    try:
        processes = [psutil.Process(pid) for pid in dict.fromkeys(args.pid)]
        for process in processes:
            if process.name().lower() not in ("deziromenu.exe", "deziromenud.exe", "seekfs.exe"):
                parser.error("Select only DeziroMenu, deziromenud or SeekFS PIDs.")
        watch(processes, args.seconds)
    except psutil.Error as error:
        raise SystemExit(f"Could not sample process: {error}") from error


if __name__ == "__main__":
    main()
