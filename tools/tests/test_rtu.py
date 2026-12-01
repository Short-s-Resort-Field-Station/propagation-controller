"""Modbus RTU framing and the bench scripts, against a fake serial port."""
import struct

import pytest

import mbdump
import mbmon
import mbscan
import mbwrite
import rtu


def frame_with_crc(body):
    return body + rtu.crc16(body)


class FakePort:
    """Answers each written frame from a function; records what was written."""

    def __init__(self, answer):
        self.answer = answer
        self.written = []
        self.pending = b""

    def reset_input_buffer(self):
        self.pending = b""

    def write(self, data):
        self.written.append(data)
        self.pending = self.answer(data)

    def read(self, size):
        out, self.pending = self.pending[:size], b""
        return out

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def read_reply(addr, fc, values):
    return frame_with_crc(struct.pack(">BBB", addr, fc, 2 * len(values)) + struct.pack(">" + "H" * len(values), *values))


@pytest.fixture(autouse=True)
def no_sleep(monkeypatch):
    monkeypatch.setattr(rtu.time, "sleep", lambda s: None)
    for mod in (mbmon, mbdump, mbwrite):
        monkeypatch.setattr(mod.time, "sleep", lambda s: None)


# ---- framing -------------------------------------------------------------------

def test_crc16_known_vector():
    # Read one holding register at address 1: the textbook frame 01 03 00 00 00 01 84 0A.
    assert rtu.request(1, 3, 0, 1).hex() == "010300000001840a"


def test_crc16_of_frame_with_crc_is_zero():
    full = rtu.request(6, 4, 0x1000, 8)
    assert rtu.crc16(full) == b"\x00\x00"


def test_check_reply():
    good = read_reply(1, 3, [1, 2])
    assert rtu.check_reply(good, 1, 3)
    assert not rtu.check_reply(good, 2, 3)          # another address
    assert not rtu.check_reply(good, 1, 4)          # another function
    assert not rtu.check_reply(good[:-1] + b"\x00", 1, 3)  # bad CRC
    assert not rtu.check_reply(b"", 1, 3)
    with pytest.raises(rtu.ModbusException) as e:
        rtu.check_reply(frame_with_crc(bytes([1, 0x83, 2])), 1, 3)
    assert e.value.code == 2
    # A garbled exception frame is not reported as an exception.
    assert not rtu.check_reply(bytes([1, 0x83, 2, 0, 0]), 1, 3)


def test_read_regs():
    port = FakePort(lambda req: read_reply(req[0], req[1], [10, 20, 30]))
    assert rtu.read_regs(port, 6, 3, 0, 3) == [10, 20, 30]
    assert port.written == [rtu.request(6, 3, 0, 3)]
    assert rtu.read_regs(FakePort(lambda req: b""), 6, 3, 0, 3) is None


def test_parse_int_and_list():
    assert rtu.parse_int("6", "ADDR", 1, 247) == 6
    for bad in ("x", "0", "248"):
        with pytest.raises(SystemExit):
            rtu.parse_int(bad, "ADDR", 1, 247)
    assert rtu.parse_list("9600,4800", "BAUDS", 1200, 115200) == [9600, 4800]


# ---- scripts: arguments are checked before the port is opened ------------------

@pytest.fixture
def no_port(monkeypatch):
    def refuse(*a, **k):
        raise AssertionError("port opened")
    monkeypatch.setattr(rtu, "open_port", refuse)


@pytest.mark.parametrize("script,argv", [
    (mbmon, []), (mbmon, ["9600", "1"]), (mbmon, ["9600", "x", "5"]),
    (mbdump, ["9600", "1", "extra"]), (mbdump, ["fast"]),
    (mbscan, ["9600", "1", "2"]), (mbscan, ["9600,abc"]),
    (mbwrite, []), (mbwrite, ["adr"]), (mbwrite, ["addr", "1"]), (mbwrite, ["addr", "1", "300"]),
    (mbwrite, ["baud", "6", "5"]),
])
def test_bad_arguments_exit_without_touching_the_bus(no_port, script, argv):
    with pytest.raises(SystemExit):
        script.main(argv)


# ---- scripts: what goes on the wire and what is printed -------------------------

def use_port(monkeypatch, answer):
    opened = []

    def open_port(baud, timeout):
        port = FakePort(answer)
        opened.append((baud, timeout, port))
        return port

    monkeypatch.setattr(rtu, "open_port", open_port)
    return opened


def test_mbmon_prints_registers(monkeypatch, capsys):
    clock = iter([0.0, 0.0, 0.5, 2.0])
    monkeypatch.setattr(mbmon.time, "time", lambda: next(clock))
    opened = use_port(monkeypatch, lambda req: read_reply(req[0], 3, list(range(8))))
    mbmon.main(["4800", "6", "1"])
    assert opened[0][:2] == (4800, 0.2)
    assert capsys.readouterr().out == "  0.5s regs0-7=[0, 1, 2, 3, 4, 5, 6, 7]\n"


def test_mbdump_output(monkeypatch, capsys):
    def answer(req):
        fc, reg = req[1], struct.unpack(">H", req[2:4])[0]
        if fc == 4 and reg == 0:
            return read_reply(1, 4, [0x10] * (struct.unpack(">H", req[4:6])[0]))
        if fc == 3 and reg == 0x100:
            return frame_with_crc(bytes([1, 0x83, 2]))
        return b""

    use_port(monkeypatch, answer)
    mbdump.main([])
    out = capsys.readouterr().out.splitlines()
    assert out[0] == "fc4 @0x0000: ['0x10', '0x10', '0x10', '0x10', '0x10', '0x10', '0x10', '0x10']"
    assert out[1] == "fc3 @0x0100: EXC2"
    assert out[2] == "--- fc4 regs 0-3, five reads 1 s apart (watch for change):"
    assert out[3:] == ["[16, 16, 16, 16]"] * 5


def test_mbscan_hits(monkeypatch, capsys):
    def answer(req):
        if req[0] == 6 and req[1] == 3:
            return read_reply(6, 3, [1, 2, 3, 4])
        if req[0] == 6 and req[1] == 4:
            return frame_with_crc(bytes([6, 0x84, 1]))
        return b""

    opened = use_port(monkeypatch, answer)
    mbscan.main(["4800", "5,6"])
    assert [(b, t) for b, t, _ in opened] == [(4800, 0.15)]
    out = capsys.readouterr().out.splitlines()
    assert out == ["HIT baud=4800 addr=6 fc=3 raw=" + read_reply(6, 3, [1, 2, 3, 4]).hex(),
                   "HIT baud=4800 addr=6 fc=4 raw=" + frame_with_crc(bytes([6, 0x84, 1])).hex(),
                   "scanned baud 4800"]


class Transmitter:
    """A level transmitter at (addr, baud) whose register 0 is its address and
    register 1 its baud code; it changes after replying to a write."""

    def __init__(self):
        self.addr, self.baud, self.regs = 1, 9600, [1, 3, 0, 0, 0, 0, 0, 0]

    def answer_at(self, baud):
        def answer(req):
            if baud != self.baud or req[0] != self.addr:
                return b""
            if req[1] == 3:
                return read_reply(self.addr, 3, self.regs)
            if req[1] == 6:
                reg, value = struct.unpack(">HH", req[2:6])
                reply = req
                self.regs[reg] = value
                if reg == 0:
                    self.addr = value
                else:
                    self.baud = {2: 4800, 3: 9600}[value]
                return reply
            return b""
        return answer


def test_mbwrite_recovery_sequence(monkeypatch, capsys):
    dev = Transmitter()
    monkeypatch.setattr(rtu, "open_port", lambda baud, timeout: FakePort(dev.answer_at(baud)))
    mbwrite.main(["addr"])
    assert (dev.addr, dev.baud) == (6, 9600)
    mbwrite.main(["baud"])
    assert (dev.addr, dev.baud) == (6, 4800)
    out = capsys.readouterr().out.splitlines()
    assert out == [
        "before: [1, 3, 0, 0, 0, 0, 0, 0]",
        "write addr 1->6 reply: " + rtu.request(1, 6, 0, 6).hex(),
        "read @addr6 9600: [6, 3, 0, 0, 0, 0, 0, 0]",
        "read @addr1 9600: None",
        "before: [6, 3, 0, 0, 0, 0, 0, 0]",
        "write baud code 3->2 reply: " + rtu.request(6, 6, 1, 2).hex(),
        "read @addr6 4800: [6, 2, 0, 0, 0, 0, 0, 0]",
    ]


def test_mbwrite_explicit_targets(monkeypatch):
    dev = Transmitter()
    monkeypatch.setattr(rtu, "open_port", lambda baud, timeout: FakePort(dev.answer_at(baud)))
    mbwrite.main(["addr", "1", "7"])
    mbwrite.main(["baud", "7", "2"])
    assert (dev.addr, dev.baud) == (7, 4800)


def test_read_regs_rejects_a_reply_whose_byte_count_lies():
    body = struct.pack(">BBB", 1, 3, 6) + struct.pack(">HH", 1, 2)  # says 6 bytes, carries 4
    port = FakePort(lambda req: frame_with_crc(body))
    assert rtu.read_regs(port, 1, 3, 0, 3) is None


def test_mb_port_environment_variable(monkeypatch):
    opened = []

    class FakeSerialModule:
        @staticmethod
        def Serial(device, baud, **kw):
            opened.append(device)

    monkeypatch.setattr(rtu, "serial", FakeSerialModule)
    rtu.open_port(9600, 0.2)
    monkeypatch.setenv("MB_PORT", "/dev/ttyUSB7")
    rtu.open_port(9600, 0.2)
    assert opened == [rtu.PORT, "/dev/ttyUSB7"]


def test_mbwrite_baud_reports_the_code_it_read(monkeypatch, capsys):
    dev = Transmitter()
    dev.addr, dev.baud, dev.regs[0], dev.regs[1] = 6, 4800, 6, 2
    monkeypatch.setattr(rtu, "open_port", lambda baud, timeout: FakePort(dev.answer_at(baud)))
    mbwrite.main(["baud", "6", "3"])
    out = capsys.readouterr().out.splitlines()
    assert out[0] == "before: None"  # at 4800 it does not answer the 9600 read
    assert out[1].startswith("write baud code ?->3 reply:")
