"""Check direct input in disposable KWin Wayland sessions."""

import argparse
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


TESTS = Path(__file__).resolve().parent
ROOT = TESTS.parents[1]
LOG_DIR = ROOT / "build/integration"


def run_check(test_dir, probe, target):
    runtime = test_dir / "runtime"
    runtime.mkdir(parents=True, mode=0o700)
    data = test_dir / "data"
    bundle = data / "dictate-lite"
    env = os.environ.copy()
    for inherited in ("DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET",
                      "FCITX_ADDON_DIRS", "GTK_IM_MODULE", "QT_IM_MODULE", "XMODIFIERS"):
        env.pop(inherited, None)
    env.update(
        XDG_RUNTIME_DIR=str(runtime),
        XDG_DATA_HOME=str(data),
        XDG_CONFIG_HOME=str(test_dir / "config"),
        XDG_CACHE_HOME=str(test_dir / "cache"),
        XDG_STATE_HOME=str(test_dir / "state"),
        XDG_DATA_DIRS="/usr/local/share:/usr/share",
        DICTATION_TEST_PYTHON=sys.executable,
        DICTATION_TEST_DRIVER=str(TESTS / "verify.py"),
        DICTATION_TEST_PROBE=str(probe),
        DICTATION_TEST_TARGET=target,
        QT_QPA_PLATFORM="wayland",
        QT_QPA_PLATFORMTHEME="generic",
        LIBGL_ALWAYS_SOFTWARE="1",
    )

    setup = [sys.executable, str(ROOT / "setup/desktop.py")]
    subprocess.run([*setup, "install"], env=env, check=True)
    driver = test_dir / "start-test"
    driver.write_text('#!/bin/sh\nexec "$DICTATION_TEST_PYTHON" "$DICTATION_TEST_DRIVER"\n')
    driver.chmod(0o755)

    log = LOG_DIR / f"{target}.log"
    with log.open("w") as output:
        result = subprocess.run([
            "timeout", "--kill-after=5s", "35s", "dbus-run-session", "--",
            "kwin_wayland", "--virtual", "--no-lockscreen", "--no-global-shortcuts",
            "--no-kactivities", "--socket", "wayland-dictate-test",
            "--inputmethod", str(bundle / "bin/start-fcitx5"),
            "--exit-with-session", str(driver),
        ], env=env, stdout=output, stderr=subprocess.STDOUT)

    lines = log.read_text(errors="replace").splitlines()
    expected = {
        "editor": "Qt editor rejected insertion across two empty fields",
        "konsole": "Konsole received one Unicode transcript",
    }[target]
    if result.returncode or not any(line.startswith(expected) for line in lines):
        print("\n".join(lines[-30:]), file=sys.stderr)
        raise RuntimeError(f"{target} integration check failed. See {log}.")
    for line in lines:
        if line.startswith(("Qt editor", "Konsole received", "Recording indicator")):
            print(line)

    keep = bundle / "unrelated-user-file"
    keep.touch()
    subprocess.run([*setup, "uninstall"], env=env, check=True)
    if not keep.is_file() or any((data / "applications").glob("local.dictatelite.*.desktop")):
        raise RuntimeError("Uninstall failed to remove only the managed files")
    if (bundle / "bin/groq-dictate-direct").exists():
        raise RuntimeError("Uninstall left the installed recorder behind")
    if (bundle / "bin/dictate-lite-indicator").exists():
        raise RuntimeError("Uninstall left the recording indicator behind")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default="go")
    args = parser.parse_args()
    LOG_DIR.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="dictate-lite-test-") as scratch:
        directory = Path(scratch)
        probe = directory / "bridge-probe"
        shutil.copyfile(ROOT / "input.go", directory / "input.go")
        shutil.copyfile(TESTS / "probe.go", directory / "probe.go")
        subprocess.run([
            args.go, "build", "-o", str(probe),
            str(directory / "input.go"), str(directory / "probe.go"),
        ], cwd=ROOT, check=True)
        for target in ("editor", "konsole"):
            run_check(directory / target, probe, target)


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        sys.exit(f"Dictate Lite integration checks: {error}")
