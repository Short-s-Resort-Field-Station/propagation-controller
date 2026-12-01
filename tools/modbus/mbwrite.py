#!/usr/bin/env python3
"""Recommission the reservoir level transmitter after a power loss.

The transmitter forgets its settings when it loses power and comes back at
address 1, 9600 baud. The controller expects it at address 6, 4800 baud.
Stop the controller daemon first (it owns the bus), then run the two steps in
order, checking each one's reads before the next:

    python3 mbwrite.py addr [FROM TO]    move address FROM to TO (default 1 6), at 9600
    python3 mbwrite.py baud [ADDR CODE]  set baud code CODE at ADDR (default 6 2), then
                                         find it again at the common bauds

The transmitter's register 0 is its address and register 1 its baud code
(2 = 4800, 3 = 9600, the factory setting). Only those two codes are accepted.
Needs pyserial.
"""
import sys
import time
from typing import List, Optional

import rtu

USAGE = "usage: mbwrite.py addr [FROM TO] | mbwrite.py baud [ADDR CODE]"
BAUD_CODES = {2: 4800, 3: 9600}  # the transmitter's register 1; 3 is its factory setting
VERIFY_BAUDS = (4800, 9600, 2400, 1200, 19200)


def read_or_none(port: "rtu.serial.Serial", addr: int) -> Optional[List[int]]:
    """Holding registers 0-7 at addr, or None for no reply or an exception."""
    try:
        return rtu.read_regs(port, addr, 3, 0, 8, wait=0.2)
    except rtu.ModbusException:
        return None


def move_address(old: int, new: int) -> None:
    with rtu.open_port(9600, 0.3) as port:
        print("before:", read_or_none(port, old))
        print(f"write addr {old}->{new} reply:", rtu.write_reg(port, old, 0, new).hex())
        time.sleep(0.5)
        print(f"read @addr{new} 9600:", read_or_none(port, new))
        print(f"read @addr{old} 9600:", read_or_none(port, old))


def set_baud(addr: int, code: int) -> None:
    """Write the baud code at 9600, then look for the transmitter at the baud
    that code means first and the other common bauds after."""
    with rtu.open_port(9600, 0.3) as port:
        before = read_or_none(port, addr)
        print("before:", before)
        old = before[1] if before else "?"
        print(f"write baud code {old}->{code} reply:", rtu.write_reg(port, addr, 1, code).hex())
    time.sleep(0.8)
    expected = BAUD_CODES[code]
    for baud in (expected,) + tuple(b for b in VERIFY_BAUDS if b != expected):
        with rtu.open_port(baud, 0.3) as port:
            values = read_or_none(port, addr)
        print(f"read @addr{addr} {baud}:", values)
        if values:
            break


def main(argv: List[str]) -> None:
    if not argv or argv[0] not in ("addr", "baud") or len(argv) not in (1, 3):
        sys.exit(USAGE)
    step, rest = argv[0], argv[1:]
    if step == "addr":
        old = rtu.parse_int(rest[0], "FROM", 1, 247) if rest else 1
        new = rtu.parse_int(rest[1], "TO", 1, 247) if rest else 6
        move_address(old, new)
    else:
        addr = rtu.parse_int(rest[0], "ADDR", 1, 247) if rest else 6
        code = rtu.parse_int(rest[1], "CODE", min(BAUD_CODES), max(BAUD_CODES)) if rest else 2
        set_baud(addr, code)


if __name__ == "__main__":
    main(sys.argv[1:])
