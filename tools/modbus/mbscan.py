#!/usr/bin/env python3
"""Find Modbus devices on the bus: try every address at each baud with fc 3
and fc 4 and print each reply, including exception replies, as a HIT.

    python3 mbscan.py [BAUDS] [ADDRS]
        BAUDS  comma-separated, default 9600,4800,19200
        ADDRS  comma-separated, default 1-32 and 255

Stop the controller daemon first; it owns the bus. Needs pyserial.
"""
import sys
from typing import List, Optional

import rtu

USAGE = "usage: mbscan.py [BAUDS] [ADDRS]   (comma-separated lists)"
DEFAULT_BAUDS = [9600, 4800, 19200]
DEFAULT_ADDRS = list(range(1, 33)) + [0xFF]
# Seconds to wait for a reply: slower bauds take longer to answer.
FAST_BAUD = 9600
WAIT_FAST, WAIT_SLOW = 0.12, 0.25


def probe(port: "rtu.serial.Serial", addr: int, fc: int, wait: float) -> Optional[bytes]:
    """The raw reply to a read of registers 0-3, if it is a valid reply or a
    valid exception reply from addr; else None."""
    reply = rtu.transact(port, rtu.request(addr, fc, 0, 4), wait, 64)
    try:
        return reply if rtu.check_reply(reply, addr, fc) else None
    except rtu.ModbusException:
        return reply


def main(argv: List[str]) -> None:
    if len(argv) > 2:
        sys.exit(USAGE)
    bauds = rtu.parse_list(argv[0], "BAUDS", 1200, 115200) if len(argv) > 0 else DEFAULT_BAUDS
    addrs = rtu.parse_list(argv[1], "ADDRS", 0, 255) if len(argv) > 1 else DEFAULT_ADDRS
    for baud in bauds:
        wait = WAIT_FAST if baud >= FAST_BAUD else WAIT_SLOW
        with rtu.open_port(baud, 0.15) as port:
            for addr in addrs:
                for fc in (3, 4):
                    reply = probe(port, addr, fc, wait)
                    if reply:
                        print(f"HIT baud={baud} addr={addr} fc={fc} raw={reply.hex()}", flush=True)
        print(f"scanned baud {baud}", flush=True)


if __name__ == "__main__":
    main(sys.argv[1:])
