"""Tests for the self-updater: the component list, which release is newest,
whether the installed build is that release, reading SHA256SUMS, and the
controller's and an add-on's install, health and rollback steps with the
network, the daemon and systemctl faked. Run with
`python3 -m unittest discover deploy/update/tests`."""
import hashlib
import importlib.util
import io
import json
import os
import re
import shutil
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("propagation_update", os.path.join(HERE, "..", "propagation-update.py"))
upd = importlib.util.module_from_spec(spec)
# @dataclass looks its module up in sys.modules, so register it before running.
sys.modules[spec.name] = upd
spec.loader.exec_module(upd)  # channel() falls back to the defaults off the unit


class PickNewest(unittest.TestCase):
    TAG = re.compile(r"^test-([0-9a-f]{7,40})$")

    def test_sorts_by_publish_time_not_list_order(self):
        rels = [
            {"tag_name": "test-aaaaaaa", "published_at": "2026-11-27T10:00:00Z"},
            {"tag_name": "test-bbbbbbb", "published_at": "2026-11-29T10:00:00Z"},
            {"tag_name": "test-ccccccc", "published_at": "2026-11-28T10:00:00Z"},
        ]
        self.assertEqual(upd.pick_newest(rels, self.TAG)["tag_name"], "test-bbbbbbb")

    def test_skips_drafts_and_other_channels(self):
        rels = [
            {"tag_name": "test-ddddddd", "published_at": "2026-11-30T10:00:00Z", "draft": True},
            {"tag_name": "build-eeeeeee", "published_at": "2026-11-30T11:00:00Z"},
            {"tag_name": "test-fffffff", "created_at": "2026-11-01T00:00:00Z"},
        ]
        self.assertEqual(upd.pick_newest(rels, self.TAG)["tag_name"], "test-fffffff")
        self.assertIsNone(upd.pick_newest([], self.TAG))


class SameBuild(unittest.TestCase):
    def test_short_or_long_sha(self):
        self.assertTrue(upd.same_build("7a20891-202611290455", "7a20891"))
        self.assertTrue(upd.same_build("7a20891-202611290455", "7a20891c0ffee0000000000000000000000000ab"))
        self.assertTrue(upd.same_build("7a20891c0ffee-202611290455", "7a20891"))
        self.assertFalse(upd.same_build("0d7d622-202611280455", "7a20891"))

    def test_unknown_build_is_never_the_release(self):
        self.assertFalse(upd.same_build("", "7a20891"))
        self.assertFalse(upd.same_build("-202611290455", "7a20891"))


class ParseSums(unittest.TestCase):
    def test_text_and_binary_forms(self):
        sums = upd.parse_sums("abc123  propagationd-linux-amd64\ndef456 *deploy.tar.gz\n\nnot a line with three parts\n")
        self.assertEqual(sums, {"propagationd-linux-amd64": "abc123", "deploy.tar.gz": "def456"})


class Components(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.dir)
        self.channel = os.path.join(self.dir, "update.json")
        self.token = os.path.join(self.dir, "update.token")

    def load(self, channel=None, token=None, files=None):
        if channel is not None:
            with open(self.channel, "w") as f:
                f.write(channel if isinstance(channel, str) else json.dumps(channel))
        if token is not None:
            with open(self.token, "w") as f:
                f.write(token)
        for name, text in (files or {}).items():
            with open(os.path.join(self.dir, name), "w") as f:
                f.write(text)
        with mock.patch.object(upd, "CHANNEL_FILE", self.channel), mock.patch.object(upd, "TOKEN_FILE", self.token), \
                mock.patch.object(upd, "log"):
            return upd.components()

    def test_no_file_is_the_controller_on_public_main(self):
        self.assertEqual(self.load(), [upd.Component("controller", upd.PUBLIC_REPO, "build", "")])

    def test_single_component_form_is_the_controller_with_update_token(self):
        got = self.load({"repo": "o/private", "prefix": "test"}, token="tok\n")
        self.assertEqual(got, [upd.Component("controller", "o/private", "test", "tok")])

    def test_unreadable_file_falls_back(self):
        self.assertEqual(self.load("{"), [upd.Component("controller", upd.PUBLIC_REPO, "build", "")])

    def test_component_list(self):
        got = self.load({"components": [
            {"name": "controller", "repo": "o/controller", "prefix": "test"},
            {"name": "vision", "repo": "o/vision", "prefix": "build", "token_file": os.path.join(self.dir, "vision.token")},
            {"name": "vision", "repo": "o/again"},
            {"name": "Bad Name", "repo": "o/x"},
            {"name": "norepo"},
            "junk",
        ]}, token="ctl", files={"vision.token": "vis"})
        self.assertEqual(got, [upd.Component("controller", "o/controller", "test", "ctl"),
                               upd.Component("vision", "o/vision", "build", "vis")])

    def test_addon_without_token_file_gets_no_token(self):
        got = self.load({"components": [{"name": "vision", "repo": "o/vision"}]}, token="ctl")
        self.assertEqual(got, [upd.Component("vision", "o/vision", "build", "")])

    def test_tag_re_follows_the_prefix(self):
        c = upd.Component("vision", "o/vision", "test")
        self.assertTrue(c.tag_re.match("test-abc1234"))
        self.assertFalse(c.tag_re.match("build-abc1234"))


def _sums(files):
    return "".join(f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in files.items())


class DownloadVerified(unittest.TestCase):
    FILES = {"propagationd-linux-amd64": b"daemon", "propagation-watchdog-linux-amd64": b"watchdog",
             "deploy.tar.gz": b"tarball"}

    def run_with(self, sums_text):
        files = dict(self.FILES, SHA256SUMS=sums_text.encode())
        assets = {n: {"name": n} for n in files}
        with tempfile.TemporaryDirectory() as tmp, \
                mock.patch.object(upd, "fetch_asset", side_effect=lambda a, token, timeout: files[a["name"]]), \
                mock.patch.object(upd, "log"):
            ok = upd.download_verified(tmp, assets)
            written = sorted(os.listdir(tmp))
        return ok, written

    def test_matching_sums_pass(self):
        ok, written = self.run_with(_sums(self.FILES))
        self.assertTrue(ok)
        self.assertEqual(written, sorted(upd.ASSETS))

    def test_one_bad_digest_fails(self):
        bad = dict(self.FILES, **{"deploy.tar.gz": b"tampered"})
        ok, _ = self.run_with(_sums(bad))
        self.assertFalse(ok)

    def test_missing_line_fails(self):
        partial = {k: v for k, v in self.FILES.items() if k != "propagation-watchdog-linux-amd64"}
        ok, _ = self.run_with(_sums(partial))
        self.assertFalse(ok)


class RunInstall(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.opt = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)
        self.addCleanup(shutil.rmtree, self.opt)
        with tarfile.open(os.path.join(self.tmp, "deploy.tar.gz"), "w:gz") as tf:
            data = b"#!/bin/sh\n"
            info = tarfile.TarInfo("deploy/install.sh")
            info.size = len(data)
            tf.addfile(info, io.BytesIO(data))
        with open(os.path.join(self.opt, "propagationd"), "w") as f:
            f.write("old daemon")

    def run_install(self, returncode):
        done = mock.Mock(returncode=returncode, stdout="out", stderr="err")
        with mock.patch.object(upd, "OPT", self.opt), mock.patch.object(upd, "log"), \
                mock.patch.object(upd.subprocess, "run", return_value=done) as run:
            ok = upd.run_install(self.tmp, "build-abc1234")
        return ok, run

    def test_keeps_prev_and_runs_install_sh_with_fixed_argv(self):
        ok, run = self.run_install(0)
        self.assertTrue(ok)
        with open(os.path.join(self.opt, "propagationd.prev")) as f:
            self.assertEqual(f.read(), "old daemon")
        self.assertFalse(os.path.exists(os.path.join(self.opt, "propagation-watchdog.prev")))
        args, kwargs = run.call_args
        self.assertEqual(args[0], ["sh", "install.sh", os.path.join(self.tmp, "propagationd-linux-amd64"),
                                   os.path.join(self.tmp, "propagation-watchdog-linux-amd64")])
        self.assertEqual(kwargs["cwd"], os.path.join(self.tmp, "deploy"))
        self.assertEqual(kwargs["timeout"], upd.INSTALL_TIMEOUT)
        self.assertTrue(os.path.exists(os.path.join(self.tmp, "deploy", "install.sh")))

    def test_failed_install_is_reported(self):
        ok, _ = self.run_install(2)
        self.assertFalse(ok)


class CameUpHealthy(unittest.TestCase):
    def test_true_once_the_new_build_is_ok(self):
        answers = iter([("", None), ("abc1234-202611300000", "degraded"), ("abc1234-202611300000", "ok")])
        with mock.patch.object(upd.time, "sleep") as sleep, mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "running_build", side_effect=lambda: next(answers)):
            self.assertTrue(upd.came_up_healthy("abc1234"))
        self.assertEqual(sleep.call_count, 3)

    def test_degraded_before_and_after_counts_as_up(self):
        # A hardware fault the new build cannot cure must not cause a rollback
        # and a fresh install every ten minutes.
        with mock.patch.object(upd.time, "sleep"), mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "running_build", return_value=("abc1234-202611300000", "degraded")):
            self.assertTrue(upd.came_up_healthy("abc1234", "degraded"))
            self.assertFalse(upd.came_up_healthy("abc1234", "ok"))
            self.assertFalse(upd.came_up_healthy("abc1234"))

    def test_false_after_the_whole_window(self):
        with mock.patch.object(upd.time, "sleep") as sleep, mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "running_build", return_value=("0000000-1", "ok")):
            self.assertFalse(upd.came_up_healthy("abc1234"))
        self.assertEqual(sleep.call_count, upd.HEALTH_CHECKS)
        self.assertEqual(upd.HEALTH_CHECKS * upd.HEALTH_INTERVAL, 90)


class RollBack(unittest.TestCase):
    def test_restores_prev_and_restarts(self):
        with tempfile.TemporaryDirectory() as opt:
            for name, text in (("propagationd", "new"), ("propagationd.prev", "old")):
                with open(os.path.join(opt, name), "w") as f:
                    f.write(text)
            with mock.patch.object(upd, "OPT", opt), mock.patch.object(upd, "log"), \
                    mock.patch.object(upd.subprocess, "run") as run:
                upd.roll_back()
            with open(os.path.join(opt, "propagationd")) as f:
                self.assertEqual(f.read(), "old")
            self.assertFalse(os.path.exists(os.path.join(opt, "propagation-watchdog")))
        run.assert_called_once_with(["systemctl", "restart", "propagationd"], timeout=upd.RESTART_TIMEOUT)


CONTROLLER = upd.Component("controller", "o/controller", "build")
VISION = upd.Component("vision", "o/vision", "build", "vis-token")


class Main(unittest.TestCase):
    def setUp(self):
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d)
        self.lock = os.path.join(d, "lock")

    def run_main(self, comps, argv=("propagation-update.py",), **extra):
        ps = [mock.patch.object(upd, "LOCK", self.lock), mock.patch.object(upd, "log"),
              mock.patch.object(upd, "components", return_value=comps),
              mock.patch.object(upd.sys, "argv", list(argv))]
        ps += [mock.patch.object(upd, k, **v) for k, v in extra.items()]
        mocks = [x.start() for x in ps]
        try:
            return upd.main(), dict(zip(["LOCK", "log", "components", "argv"] + list(extra), mocks))
        finally:
            for x in ps:
                x.stop()

    def test_fresh_lock_means_another_run(self):
        with open(self.lock, "w") as f:
            f.write("1")
        rc, m = self.run_main([CONTROLLER], newest_release={"return_value": None})
        self.assertEqual(rc, 0)
        m["newest_release"].assert_not_called()

    def test_failed_download_returns_1_and_removes_lock(self):
        rel = {"tag_name": "build-abc1234", "assets": [{"name": n} for n in upd.ASSETS]}
        rc, m = self.run_main([CONTROLLER], newest_release={"return_value": rel},
                              running_build={"return_value": ("0000000-1", "ok")},
                              rack_idle={"return_value": True},
                              download_verified={"return_value": False},
                              run_install={})
        self.assertEqual(rc, 1)
        m["run_install"].assert_not_called()
        self.assertFalse(os.path.exists(self.lock))

    def test_check_only_never_downloads(self):
        rel = {"tag_name": "build-abc1234", "assets": []}
        rc, m = self.run_main([CONTROLLER, VISION], argv=["propagation-update.py", "--check"],
                              newest_release={"return_value": rel},
                              running_build={"return_value": ("0000000-1", "ok")},
                              installed_addon={"return_value": ""},
                              download_verified={}, download_addon={})
        self.assertEqual(rc, 0)
        m["download_verified"].assert_not_called()
        m["download_addon"].assert_not_called()

    def test_each_component_on_its_own_channel(self):
        rels = {"controller": {"tag_name": "build-abc1234"}, "vision": {"tag_name": "build-def5678"}}
        rc, m = self.run_main([CONTROLLER, VISION], newest_release={"side_effect": lambda c: rels[c.name]},
                              running_build={"return_value": ("abc1234-1", "ok")},
                              installed_addon={"return_value": ""},
                              rack_idle={"return_value": True},
                              install_controller={}, install_addon={"return_value": 0})
        self.assertEqual(rc, 0)
        m["install_controller"].assert_not_called()  # already on abc1234
        m["install_addon"].assert_called_once_with(VISION, rels["vision"], "def5678")

    def test_waits_for_an_idle_rack(self):
        rc, m = self.run_main([VISION], newest_release={"return_value": {"tag_name": "build-def5678"}},
                              installed_addon={"return_value": "0000000"},
                              rack_idle={"return_value": False}, install_addon={})
        self.assertEqual(rc, 0)
        m["install_addon"].assert_not_called()

    def test_one_failing_component_does_not_stop_the_next(self):
        def newest(c):
            if c.name == "controller":
                raise OSError("network down")
            return {"tag_name": "build-def5678"}
        rc, m = self.run_main([CONTROLLER, VISION], newest_release={"side_effect": newest},
                              installed_addon={"return_value": ""}, rack_idle={"return_value": True},
                              install_addon={"return_value": 1})
        self.assertEqual(rc, 1)
        m["install_addon"].assert_called_once()
        self.assertFalse(os.path.exists(self.lock))


def _tarball(path, files):
    with tarfile.open(path, "w:gz") as tf:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            tf.addfile(info, io.BytesIO(data))


class AddonDownload(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)

    def run_with(self, files, sums_for=None):
        sums = _sums(sums_for if sums_for is not None else files).encode()
        everything = dict(files, SHA256SUMS=sums)
        assets = {n: {"name": n} for n in everything}
        tokens = []
        def get(a, token, timeout=300):
            tokens.append(token)
            return everything[a["name"]]
        with mock.patch.object(upd, "fetch_asset", side_effect=get), mock.patch.object(upd, "log"):
            ok = upd.download_addon(self.tmp, VISION, assets)
        return ok, tokens

    def test_downloads_and_verifies_every_named_file_with_the_token(self):
        ok, tokens = self.run_with({"propagation-vision-linux-amd64": b"bin", "vision.tar.gz": b"tar"})
        self.assertTrue(ok)
        self.assertEqual(set(tokens), {"vis-token"})
        self.assertEqual(sorted(os.listdir(self.tmp)), ["SHA256SUMS", "propagation-vision-linux-amd64", "vision.tar.gz"])

    def test_mismatch_fails(self):
        ok, _ = self.run_with({"a": b"tampered"}, sums_for={"a": b"original"})
        self.assertFalse(ok)

    def test_a_named_file_the_release_lacks_fails(self):
        ok, _ = self.run_with({"a": b"x"}, sums_for={"a": b"x", "b": b"y"})
        self.assertFalse(ok)

    def test_a_path_in_sums_is_refused(self):
        ok, _ = self.run_with({"a": b"x"}, sums_for={"../a": b"x"})
        self.assertFalse(ok)


class AddonInstall(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.state = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)
        self.addCleanup(shutil.rmtree, self.state)

    def test_finds_install_sh_in_an_unpacked_tarball(self):
        _tarball(os.path.join(self.tmp, "vision.tar.gz"), {"propagation-vision/install.sh": b"#!/bin/sh\n",
                                                            "propagation-vision/deep/x/install.sh": b"no"})
        upd.unpack(self.tmp)
        self.assertEqual(upd.find_install_sh(self.tmp), os.path.join(self.tmp, "propagation-vision", "install.sh"))

    def test_runs_its_own_install_sh_with_the_release_dir(self):
        with open(os.path.join(self.tmp, "install.sh"), "w") as f:
            f.write("#!/bin/sh\n")
        done = mock.Mock(returncode=0, stdout="", stderr="")
        with mock.patch.object(upd.subprocess, "run", return_value=done) as run, mock.patch.object(upd, "log"):
            self.assertTrue(upd.run_addon_install(VISION, self.tmp, "build-def5678"))
        args, kwargs = run.call_args
        self.assertEqual(args[0], ["sh", "install.sh", self.tmp])
        self.assertEqual(kwargs["cwd"], self.tmp)
        self.assertEqual(kwargs["env"]["PROPAGATION_RELEASE_TAG"], "build-def5678")

    def test_no_install_sh_fails(self):
        with mock.patch.object(upd, "log"):
            self.assertFalse(upd.run_addon_install(VISION, self.tmp, "build-def5678"))

    def install(self, healthy, kept=False):
        rel = {"tag_name": "build-def5678", "assets": []}
        if kept:
            os.makedirs(os.path.join(self.state, "vision", "current"))
            with open(os.path.join(self.state, "vision", "installed"), "w") as f:
                f.write("build-abc1234\n")
        def download(tmp, comp, assets):
            with open(os.path.join(tmp, "install.sh"), "w") as f:
                f.write("#!/bin/sh\n")
            return True
        installs = []
        with mock.patch.object(upd, "STATE_DIR", self.state), mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "download_addon", side_effect=download), \
                mock.patch.object(upd, "run_addon_install", side_effect=lambda c, d, t: installs.append((d, t)) or True), \
                mock.patch.object(upd, "addon_came_up", return_value=healthy):
            rc = upd.install_addon(VISION, rel, "def5678")
        return rc, installs

    def test_healthy_install_keeps_the_release_for_rollback(self):
        rc, installs = self.install(True)
        self.assertEqual(rc, 0)
        self.assertEqual([t for _, t in installs], ["build-def5678"])
        with open(os.path.join(self.state, "vision", "installed")) as f:
            self.assertEqual(f.read(), "build-def5678\n")
        self.assertTrue(os.path.exists(os.path.join(self.state, "vision", "current", "install.sh")))

    def test_unhealthy_install_rolls_back_only_this_component(self):
        rc, installs = self.install(False, kept=True)
        self.assertEqual(rc, 1)
        self.assertEqual([t for _, t in installs], ["build-def5678", "build-abc1234"])
        self.assertEqual(installs[1][0], os.path.join(self.state, "vision", "current"))
        with open(os.path.join(self.state, "vision", "installed")) as f:
            self.assertEqual(f.read(), "build-abc1234\n")

    def test_unhealthy_first_install_has_nothing_to_roll_back_to(self):
        rc, installs = self.install(False)
        self.assertEqual(rc, 1)
        self.assertEqual(len(installs), 1)


class AddonHealth(unittest.TestCase):
    def test_prefix_from_the_controller_and_build_from_health(self):
        answers = {
            upd.LOCAL + "/addons": json.dumps({"addons": [{"name": "vision", "prefix": "/api/v1/cams"}]}).encode(),
            upd.LOCAL_ROOT + "/api/v1/cams/health": json.dumps({"status": "ok", "build": "def5678-202611300000"}).encode(),
        }
        with mock.patch.object(upd, "fetch", side_effect=lambda url, **kw: answers[url]), mock.patch.object(upd, "log"):
            self.assertEqual(upd.addon_health("vision"), (200, {"status": "ok", "build": "def5678-202611300000"}))
            self.assertEqual(upd.installed_addon(VISION), "def5678-202611300000")

    def test_installed_falls_back_to_the_recorded_tag(self):
        with tempfile.TemporaryDirectory() as state:
            os.makedirs(os.path.join(state, "vision"))
            with open(os.path.join(state, "vision", "installed"), "w") as f:
                f.write("build-abc1234\n")
            with mock.patch.object(upd, "STATE_DIR", state), mock.patch.object(upd, "log"), \
                    mock.patch.object(upd, "addon_health", return_value=(200, {"status": "ok"})):
                self.assertEqual(upd.installed_addon(VISION), "abc1234")

    def test_came_up_needs_200_and_the_new_build_when_named(self):
        answers = iter([(502, {}), (200, {"build": "abc1234-1"}), (200, {"build": "def5678-2"})])
        with mock.patch.object(upd.time, "sleep"), mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "addon_health", side_effect=lambda name: next(answers)):
            self.assertTrue(upd.addon_came_up(VISION, "def5678"))
        with mock.patch.object(upd.time, "sleep"), mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "addon_health", return_value=(200, {})):
            self.assertTrue(upd.addon_came_up(VISION, "def5678"))
        with mock.patch.object(upd.time, "sleep") as sleep, mock.patch.object(upd, "log"), \
                mock.patch.object(upd, "addon_health", return_value=(502, {})):
            self.assertFalse(upd.addon_came_up(VISION, "def5678"))
        self.assertEqual(sleep.call_count, upd.HEALTH_CHECKS)


if __name__ == "__main__":
    unittest.main()
