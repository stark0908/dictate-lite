"""Install or remove the Dictate Lite files owned by the current user."""

import argparse
from contextlib import suppress
import os
from pathlib import Path
import shlex
import subprocess
import tempfile


SETUP = Path(__file__).resolve().parent
BUILD = SETUP.parent / "build"
ARTIFACTS = {
    "bin/groq-dictate-direct": ("groq-dictate-direct", 0o755),
    "bin/dictate-lite-indicator": ("stage/bin/dictate-lite-indicator", 0o755),
    "lib/fcitx5/libgroqdictateinput.so": ("stage/lib/fcitx5/libgroqdictateinput.so", 0o755),
    "share/fcitx5/addon/groqdictateinput.conf": ("stage/share/fcitx5/addon/groqdictateinput.conf", 0o644),
}
APPLICATIONS = {
    "local.dictatelite.Toggle.desktop": ("dictate-lite.desktop.in", "bin/groq-dictate-direct"),
    "local.dictatelite.Fcitx5.desktop": ("fcitx5.desktop.in", "bin/start-fcitx5"),
}


def user_data_dir():
    configured = Path(os.environ.get("XDG_DATA_HOME") or Path.home() / ".local/share")
    return configured if configured.is_absolute() else Path.home() / ".local/share"


def desktop_exec(path):
    if any(ord(char) < 32 for char in str(path)):
        raise ValueError("The installation path contains a control character")
    quoted = "".join("\\" + char if char in '\\"$`' else char for char in str(path))
    return '"' + quoted.replace("\\", "\\\\").replace("%", "%%") + '"'


def write_file(path, content, mode):
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as output:
            temporary = Path(output.name)
            output.write(content)
            os.fchmod(output.fileno(), mode)
        temporary.replace(path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def install(bundle, applications):
    library_dir = subprocess.check_output(
        ["pkg-config", "--variable=libdir", "Fcitx5Core"], text=True,
    ).strip()
    if not library_dir or not Path(library_dir).is_absolute():
        raise ValueError("Fcitx 5 did not report its system library directory")

    files = [
        (bundle / path, (BUILD / source).read_bytes(), mode)
        for path, (source, mode) in ARTIFACTS.items()
    ]
    wrapper = (SETUP / "start-fcitx5.in").read_text().replace(
        "@SYSTEM_ADDONS@", shlex.quote(str(Path(library_dir) / "fcitx5")),
    )
    files.append((bundle / "bin/start-fcitx5", wrapper.encode(), 0o755))
    for name, (template, executable) in APPLICATIONS.items():
        entry = (SETUP / template).read_text().replace("@EXEC@", desktop_exec(bundle / executable))
        files.append((applications / name, entry.encode(), 0o644))

    for path, content, mode in files:
        write_file(path, content, mode)
    print(f"Installed Dictate Lite in {bundle}")


def uninstall(bundle, applications):
    for name in APPLICATIONS:
        (applications / name).unlink(missing_ok=True)
    bundle_files = [bundle / name for name in ARTIFACTS] + [bundle / "bin/start-fcitx5"]
    for path in bundle_files:
        path.unlink(missing_ok=True)
    directories = {parent for path in bundle_files for parent in path.parents if bundle in parent.parents}
    for directory in sorted(directories, key=lambda path: len(path.parts), reverse=True):
        with suppress(OSError):
            directory.rmdir()
    with suppress(OSError):
        bundle.rmdir()
    print("Removed Dictate Lite's desktop entries and installed files")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["install", "uninstall"])
    args = parser.parse_args()
    data = user_data_dir()
    action = install if args.action == "install" else uninstall
    try:
        action(data / "dictate-lite", data / "applications")
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"Dictate Lite setup: {error}\n")


if __name__ == "__main__":
    main()
