#!/usr/bin/env python3
"""Dump a Modbus device's register map: eight registers at a handful of bases
with fc 4 and fc 3, then five reads of input registers 0-3 a second apart to
show which values move.

    python3 mbdump.py [BAUD] [ADDR]      defaults 9600 and 1

Stop the controller daemon first; it owns the bus. Needs pyserial.
"""
import sys
import time
from typing import List, Optional, Union

import rtu

USAGE = "usage: mbdump.py [BAUD] [ADDR]"
BASES = (0, 16, 32, 64, 100, 0x100, 0x200, 0x1000, 0x2000)


def read_or_code(port: "rtu.serial.Serial", addr: int, fc: int, reg: int, count: int) -> Union[List[int], str, None]:
    """The registers, "EXC<code>" for a Modbus exception, or None."""
    try:
        return rtu.read_regs(port, addr, fc, reg, count)
    except rtu.ModbusException as e:
        return f"EXC{e.code}"


def main(argv: List[str]) -> None:
    if len(argv) > 2:
        sys.exit(USAGE)
    baud = rtu.parse_int(argv[0], "BAUD", 1200, 115200) if len(argv) > 0 else 9600
    addr = rtu.parse_int(argv[1], "ADDR", 1, 247) if len(argv) > 1 else 1
    with rtu.open_port(baud, 0.2) as port:
        for fc in (4, 3):
            for base in BASES:
                values = read_or_code(port, addr, fc, base, 8)
                if values is not None:
                    shown = values if isinstance(values, str) else [hex(v) for v in values]
                    print(f"fc{fc} @{base:#06x}: {shown}")
        print("--- fc4 regs 0-3, five reads 1 s apart (watch for change):")
        for _ in range(5):
            print(read_or_code(port, addr, 4, 0, 4))
            time.sleep(1)


if __name__ == "__main__":
    main(sys.argv[1:])
