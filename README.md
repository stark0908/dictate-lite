# Dictate Lite

Dictate Lite is a dictation app for KDE Plasma on Wayland. Tap F9 to start and tap again to stop, or hold F9 while speaking and release it to stop. Groq transcribes the recording, and Fcitx 5 inserts the completed transcript into the original text field in one operation if it is still the active target. If that field loses focus, a notification offers to copy the transcript. The clipboard changes only when you choose **Copy transcript**.

A glowing red dot appears at the bottom-left of every connected display while the microphone is recording and disappears before transcription. It sits above app windows independently of the Plasma panel.

## Requirements

- Linux with KDE Plasma on Wayland, Fcitx 5, a PipeWire microphone, `pw-record`, `notify-send`, `wl-copy` from `wl-clipboard`, and access to Groq. The verified setup uses Arch Linux, Plasma 6.7, Fcitx 5.1.22, and Konsole.
- Go 1.22 or newer, a C compiler for cgo, a C++20 compiler, make, CMake, pkg-config, Python 3, and the development files for libsystemd, Fcitx 5, Qt 6 GUI, and LayerShellQt 6.6 or newer. The Go build was verified with 1.22.12 and 1.27.1. On Arch the Fcitx headers and D-Bus module are in `fcitx5`, and the overlay uses `qt6-base` and `layer-shell-qt`.
- The KDE integration checks also use PyQt6, Konsole, `dbus-run-session`, and KWin's virtual backend. On Arch the extra Python package is `python-pyqt6`.

Dictate Lite sends recorded audio to Groq's transcription endpoint using `whisper-large-v3-turbo`. Set a `GROQ_API_KEY` that is available to your desktop session, or place your key in `~/.config/groq/groq.key` and restrict that file to your user. The latter works when KDE launches the shortcut outside a terminal.

## Build and activate

```sh
make build
make install
```

`make install` builds and installs the recorder, recording indicator, Fcitx add-on, and two desktop entries under your user data directory, normally `~/.local/share`. It uses the installed Fcitx library location and writes the executable paths into the desktop entries.

1. In KDE **System Settings → Keyboard → Virtual Keyboard**, select **Dictate Lite (Fcitx 5)**. If KDE has not discovered the new entry, sign out and back in.
2. The add-on registers **Tap or hold to dictate** under **Dictate Lite** in **System Settings → Keyboard → Shortcuts**, with F9 as the initial key if available. When upgrading from the launcher-based shortcut, clear that older application's F9 binding and assign F9 to **Tap or hold to dictate**.
3. Focus an editor, tap to record and tap again to stop, or hold the shortcut while speaking and release to stop. A press shorter than 400 ms counts as a tap. Konsole supports single-line dictation in this version.

To roll back, remove the Dictate Lite shortcut and select your previous virtual keyboard in System Settings. Then run `make uninstall` to remove the installed Dictate Lite files.

## Run the checks

```sh
make test
```

`make test` builds the project, runs `go vet`, and installs into temporary user data directories for isolated KWin Wayland sessions. It checks the recording indicator's placement and focus behavior, clipboard preservation, short and long Unicode transcripts, duplicate requests, focus changes within an editor, single-line Konsole input, and removal of the installed files. The tests send fixed strings to the bridge and write logs under `build/integration/`.

The full shortcut-to-microphone-to-Groq flow has been verified manually on the author's KDE Plasma Wayland laptop.

## How insertion works

The first toggle captures the focused Fcitx input context and a single-use token. After transcription, the recorder presents that token over the session bus. The add-on invalidates the token on focus changes or when the original context reports a reset or a change to its surroundings, caret rectangle, or input capabilities. When the target has lost focus, the recorder offers a **Copy transcript** notification action. Other insertion errors appear as desktop notifications.

The recorder and transcription code are in [groq-dictate.go](groq-dictate.go), the Go D-Bus client is in [input.go](input.go), and the add-on is in [fcitx-addon/dictation-input.cpp](fcitx-addon/dictation-input.cpp). The recorder stores its state under `$XDG_RUNTIME_DIR`.

Konsole and other identified terminals accept single-line transcripts. Multiline input requires an identified non-terminal field that advertises multiline support. Password and sensitive fields are excluded. Focus tracking depends on application and compositor events.

The add-on currently trusts callers that can reach its session D-Bus interface. Those callers can request their own input token and submit text. The token guards against stale targets and duplicate delivery. Caller authorization needs a separate review before this is relied on in an untrusted desktop session.
