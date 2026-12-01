#!/usr/bin/env python3
"""Watch holding registers 0-7 of one Modbus device, once a second.

    python3 mbmon.py BAUD ADDR SECONDS

Prints the registers, or None when no valid reply came. Stop the controller
daemon first; it owns the bus. Needs pyserial.
"""
import sys
import time
from typing import List

import rtu

USAGE = "usage: mbmon.py BAUD ADDR SECONDS"
MAX_SECONDS = 7 * 24 * 60 * 60  # a week


def main(argv: List[str]) -> None:
    if len(argv) != 3:
        sys.exit(USAGE)
    baud = rtu.parse_int(argv[0], "BAUD", 1200, 115200)
    addr = rtu.parse_int(argv[1], "ADDR", 1, 247)
    seconds = rtu.parse_int(argv[2], "SECONDS", 1, MAX_SECONDS)
    with rtu.open_port(baud, 0.2) as port:
        started = time.time()
        while time.time() - started < seconds:
            try:
                values = rtu.read_regs(port, addr, 3, 0, 8)
            except rtu.ModbusException:
                values = None
            print(f"{time.time() - started:5.1f}s regs0-7={values}", flush=True)
            time.sleep(1)


if __name__ == "__main__":
    main(sys.argv[1:])
