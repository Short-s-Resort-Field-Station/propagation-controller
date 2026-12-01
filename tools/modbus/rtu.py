"""Modbus RTU over the rack's RS-485 adapter, shared by the bench tools here.

Plain pyserial, no Modbus library (pip install pyserial). The scripts in
tools/modbus are the canonical copies: deploy them to the unit from here
rather than editing a copy on the unit. Stop the controller daemon before
using them, since it owns the bus.

The adapter is PORT unless the MB_PORT environment variable names another
device, so a different adapter needs no edit and no new argument.

A request is address, function code, register and count (or value), then
the CRC-16/MODBUS, low byte first. A reply is checked for its CRC, the
address asked and the function code before anything in it is used; an
exception reply (function code with the top bit set) raises ModbusException.

This module also holds the two small argument checks the scripts share
(parse_int, parse_list). The scripts read their arguments by position rather
than with argparse on purpose: their command lines and messages are the
ones written into the recovery notes, and they stay exactly as they were.
"""
import os
import struct
import time
from typing import List, Optional

try:
    import serial  # pyserial
except ImportError:  # the framing and its tests work without it
    serial = None

PORT = "/dev/serial/by-id/usb-FTDI_USB-RS485-WE_FTBCX8VV-if00-port0"


class ModbusException(Exception):
    """The device answered with a Modbus exception code."""

    def __init__(self, code: int):
        super().__init__(f"modbus exception {code}")
        self.code = code


def crc16(data: bytes) -> bytes:
    """CRC-16/MODBUS of data, packed low byte first as it goes on the wire."""
    crc = 0xFFFF
    for byte in data:
        crc ^= byte
        for _ in range(8):
            crc = (crc >> 1) ^ 0xA001 if crc & 1 else crc >> 1
    return struct.pack("<H", crc)


def request(addr: int, fc: int, reg: int, value: int) -> bytes:
    """A request frame: address, function code, register, count or value, CRC."""
    body = struct.pack(">BBHH", addr, fc, reg, value)
    return body + crc16(body)


def check_reply(reply: bytes, addr: int, fc: int) -> bool:
    """True for a well-formed reply to (addr, fc); raises ModbusException if
    it is a well-formed exception reply; False for no reply or garbage."""
    if len(reply) < 5 or reply[0] != addr or crc16(reply[:-2]) != reply[-2:]:
        return False
    if reply[1] == fc | 0x80:
        raise ModbusException(reply[2])
    return reply[1] == fc


def registers(reply: bytes) -> List[int]:
    """The register values in a well-formed read reply: address, function,
    byte count, the data, then two CRC bytes."""
    count = reply[2] // 2
    return list(struct.unpack(">" + "H" * count, reply[3:3 + 2 * count]))


def transact(port: "serial.Serial", frame: bytes, wait: float, size: int) -> bytes:
    """Send one frame and read what comes back after wait seconds."""
    port.reset_input_buffer()
    port.write(frame)
    time.sleep(wait)
    return port.read(size)


def read_regs(
    port: "serial.Serial", addr: int, fc: int, reg: int, count: int, wait: float = 0.15
) -> Optional[List[int]]:
    """Read count registers with fc 3 (holding) or 4 (input). Returns the
    values, None if nothing valid came back (including a reply whose byte
    count does not match its length), or raises ModbusException."""
    reply = transact(port, request(addr, fc, reg, count), wait, 300)
    if not check_reply(reply, addr, fc) or len(reply) != 5 + reply[2]:
        return None
    return registers(reply)


def write_reg(port: "serial.Serial", addr: int, reg: int, value: int, wait: float = 0.3) -> bytes:
    """Write one holding register (fc 6). Returns the raw reply, which for a
    device that has just changed its address or baud may be empty."""
    return transact(port, request(addr, 6, reg, value), wait, 64)


def open_port(baud: int, timeout: float) -> "serial.Serial":
    """The RS-485 adapter (MB_PORT, else PORT) at baud, 8N1."""
    if serial is None:
        raise SystemExit("pyserial is needed to open the port: pip install pyserial")
    return serial.Serial(os.environ.get("MB_PORT", PORT), baud, bytesize=8, parity="N", stopbits=1, timeout=timeout)


def parse_int(text: str, name: str, low: int, high: int) -> int:
    """An integer argument in [low, high], or SystemExit naming it."""
    try:
        value = int(text)
    except ValueError:
        raise SystemExit(f"{name} must be a whole number, not {text!r}")
    if not low <= value <= high:
        raise SystemExit(f"{name} must be between {low} and {high}, not {value}")
    return value


def parse_list(text: str, name: str, low: int, high: int) -> List[int]:
    """A comma-separated list of integers in [low, high]."""
    return [parse_int(part, name, low, high) for part in text.split(",") if part.strip()]
