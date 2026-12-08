#!/usr/bin/python3
import os
from pathlib import Path
import subprocess
import time

from PyQt6.QtGui import QTextCursor
from PyQt6.QtTest import QTest
from PyQt6.QtWidgets import QApplication, QPlainTextEdit, QVBoxLayout, QWidget

probe = os.environ["DICTATION_TEST_PROBE"]


def capture():
    for _ in range(50):
        result = subprocess.run([probe], capture_output=True, text=True, timeout=3)
        if result.returncode == 0:
            return result.stdout.strip()
        QTest.qWait(100)
    raise AssertionError(result.stderr)


def commit(token, text):
    return subprocess.run(
        [probe, token], input=text, text=True, capture_output=True, timeout=3,
    )


def eventually(predicate, description):
    for _ in range(100):
        if predicate():
            return
        QTest.qWait(30)
    raise AssertionError(description)


def check_recording_indicator(app, field):
    executable = Path(os.environ["XDG_DATA_HOME"]) / "dictate-lite/bin/dictate-lite-indicator"
    log_path = Path(os.environ["XDG_RUNTIME_DIR"]) / "recording-indicator.log"
    env = dict(os.environ, WAYLAND_DEBUG="client")
    with log_path.open("w") as log:
        indicator = subprocess.Popen([executable], stdin=subprocess.PIPE, stderr=log, env=env)
        try:
            eventually(
                lambda: ".attach(wl_buffer" in log_path.read_text(errors="replace"),
                "The recording indicator did not render a Wayland buffer",
            )
            protocol = log_path.read_text(errors="replace")
            assert ".set_anchor(6)" in protocol, "The indicator did not anchor bottom-left"
            assert ".set_keyboard_interactivity(0)" in protocol, "The indicator requested keyboard focus"
            assert ".set_input_region(wl_region" in protocol, "The indicator did not set an input region"
            assert app.focusWidget() is field, "The indicator took focus away from the editor"
            indicator.stdin.close()
            assert indicator.wait(timeout=3) == 0, "The indicator did not close cleanly"
        finally:
            if indicator.poll() is None:
                indicator.kill()
                indicator.wait(timeout=3)
    print("Recording indicator rendered at the bottom-left without taking focus and closed on recorder EOF", flush=True)


def editor():
    app = QApplication([])
    window = QWidget()
    first = QPlainTextEdit()
    second = QPlainTextEdit()
    layout = QVBoxLayout(window)
    layout.addWidget(first)
    layout.addWidget(second)
    window.show()
    first.setFocus()

    clipboard = app.clipboard()
    clipboard.clear()
    first_text = "Direct input café — नमस्ते 🌱"
    token = capture()
    check_recording_indicator(app, first)
    result = commit(token, first_text)
    assert result.returncode == 0, result.stderr
    eventually(lambda: first.toPlainText() == first_text, "Editor did not insert the first transcript exactly once")
    assert clipboard.text() == "", "Direct insertion populated the empty clipboard"
    assert commit(token, first_text).returncode != 0, "The bridge accepted a reused token"
    assert first.toPlainText() == first_text, "The second request duplicated the transcript"
    print("Qt editor inserted Unicode exactly once and kept the clipboard empty", flush=True)

    sentinel = "Existing clipboard — keep me"
    clipboard.setText(sentinel)
    second_text = "second single-line transcript"
    token = capture()
    result = commit(token, second_text)
    assert result.returncode == 0, result.stderr
    eventually(lambda: first.toPlainText() == first_text + second_text, "Editor did not insert the second transcript")
    assert clipboard.text() == sentinel, "Existing clipboard contents changed"
    print("Qt editor preserved existing clipboard text", flush=True)

    QTest.qWait(150)
    long_text = "अक्षर café 🌱 " * 300
    token = capture()
    result = commit(token, long_text)
    assert result.returncode == 0, result.stderr
    eventually(lambda: first.toPlainText() == first_text + second_text + long_text,
               "Editor did not receive the entire long Unicode transcript")
    assert clipboard.text() == sentinel, "Long input changed the clipboard"
    print("Qt editor received a long Unicode transcript intact", flush=True)

    token = capture()
    second.setFocus()
    QTest.qWait(300)
    result = commit(token, "Wrong field")
    assert result.returncode != 0, "The bridge accepted a token after focus moved to another widget"
    assert second.toPlainText() == "", "The new field received the transcript"
    print("Qt editor rejected insertion after focus moved", flush=True)

    first.clear()
    second.clear()
    first.moveCursor(QTextCursor.MoveOperation.Start)
    second.moveCursor(QTextCursor.MoveOperation.Start)
    first.setFocus()
    QTest.qWait(300)
    token = capture()
    second.setFocus()
    QTest.qWait(300)
    result = commit(token, "Wrong empty field")
    assert result.returncode != 0, "Focus moved between two empty fields without invalidating the target"
    assert second.toPlainText() == "", "The newly focused empty field received the transcript"
    print("Qt editor rejected insertion across two empty fields", flush=True)


def konsole():
    output = Path(os.environ["XDG_RUNTIME_DIR"]) / "captured-terminal-input"
    process = subprocess.Popen([
        "/usr/bin/konsole", "--separate", "-e", "/usr/bin/sh", "-c",
        'stty raw -echo && exec cat > "$1"', "dictation-terminal-test", str(output),
    ])
    try:
        eventually(output.exists, "Konsole did not start the capture process")
        token = capture()
        text = "Konsole café 🌱"
        result = commit(token, text)
        assert result.returncode == 0, result.stderr
        eventually(lambda: output.read_bytes() == text.encode(), "Konsole did not receive the exact transcript bytes")
        assert commit(token, text).returncode != 0, "The bridge accepted a reused Konsole token"
        token = capture()
        result = commit(token, "first line\nsecond line")
        assert result.returncode != 0 and "single-line" in result.stderr, result.stderr
        time.sleep(0.1)
        assert output.read_bytes() == text.encode(), "Konsole received extra bytes or an Enter key"
        print("Konsole received one Unicode transcript, with no trailing Enter, and rejected multiline input", flush=True)
    finally:
        process.terminate()
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


if os.environ["DICTATION_TEST_TARGET"] == "editor":
    editor()
else:
    konsole()
