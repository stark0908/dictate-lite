package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	endpoint          = "https://api.groq.com/openai/v1/audio/transcriptions"
	showNotifications = true // Set to false to run completely headless
)

func notify(title, message string, durationMs int) {
	if !showNotifications {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send",
		"-t", strconv.Itoa(durationMs),
		"-h", "string:x-canonical-private-synchronous:groq-dictate-direct",
		"-a", "Voice Dictation",
		title,
		message,
	)
	_ = cmd.Run()
}

func offerTranscriptCopy(transcript string) {
	if !showNotifications {
		return
	}
	if _, err := exec.LookPath("wl-copy"); err != nil {
		notify("Dictation input", "The original field lost focus. Install wl-clipboard to copy the transcript.", 5000)
		return
	}

	cmd := exec.Command("notify-send",
		"-t", "0",
		"-h", "string:x-canonical-private-synchronous:groq-dictate-direct",
		"-a", "Voice Dictation",
		"-A", "copy=Copy transcript",
		"Transcript ready",
		"The original text field lost focus.",
	)
	output, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(output)) != "copy" {
		return
	}

	copyCommand := exec.Command("wl-copy")
	copyCommand.Stdin = strings.NewReader(transcript)
	if err := copyCommand.Run(); err != nil {
		notify("Dictation Error", "Could not copy the transcript", 4000)
	}
}

func getAPIKey() (string, error) {
	if key := os.Getenv("GROQ_API_KEY"); key != "" {
		return strings.TrimSpace(key), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	keyPath := filepath.Join(home, ".config", "groq", "groq.key")
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return "", fmt.Errorf("could not read key file %s: %w", keyPath, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func buildWav(pcm []byte, sampleRate, channels, bitsPerSample int) []byte {
	dataLen := len(pcm)
	totalLen := 44 + dataLen
	wav := make([]byte, totalLen)

	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(totalLen-8))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(wav[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(wav[28:32], uint32(sampleRate*channels*bitsPerSample/8))
	binary.LittleEndian.PutUint16(wav[32:34], uint16(channels*bitsPerSample/8))
	binary.LittleEndian.PutUint16(wav[34:36], uint16(bitsPerSample))
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataLen))
	copy(wav[44:], pcm)
	return wav
}

func removeRecordingPid(pidFile string) error {
	lock, err := os.OpenFile(pidFile+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	data, err := os.ReadFile(pidFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	state := strings.Fields(string(data))
	if len(state) > 0 && state[0] == strconv.Itoa(os.Getpid()) {
		return os.Remove(pidFile)
	}
	return nil
}

func startRecordingIndicator() func() {
	executable, err := os.Executable()
	if err != nil {
		return func() {}
	}
	indicator := exec.Command(filepath.Join(filepath.Dir(executable), "dictate-lite-indicator"))
	lifetime, err := indicator.StdinPipe()
	if err != nil {
		return func() {}
	}
	if err := indicator.Start(); err != nil {
		_ = lifetime.Close()
		return func() {}
	}
	exited := make(chan struct{})
	go func() {
		_ = indicator.Wait()
		close(exited)
	}()
	return func() {
		_ = lifetime.Close()
		select {
		case <-exited:
		case <-time.After(300 * time.Millisecond):
			_ = indicator.Process.Kill()
			<-exited
		}
	}
}

func runRecord(pidFile, target string, start *os.File) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)
	if start != nil {
		_, err := io.ReadFull(start, make([]byte, 1))
		start.Close()
		if err != nil {
			return
		}
	}
	defer func() { _ = removeRecordingPid(pidFile) }()

	apiKey, err := getAPIKey()
	if err != nil {
		notify("Dictation Error", "Groq API key not found", 3000)
		return
	}

	// Persistent HTTP client for connection pooling
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        5,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
		},
	}

	// TLS Pre-warming: Connect to Groq while user is speaking
	go func() {
		req, err := http.NewRequest("HEAD", "https://api.groq.com/openai/v1/models", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+apiKey)
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}
	}()

	// Start pw-record streaming raw 16kHz mono 16-bit PCM
	cmd := exec.Command("pw-record",
		"--rate", "16000",
		"--channels", "1",
		"--format", "s16",
		"--raw", "-",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		notify("Dictation Error", "Failed to access microphone", 3000)
		return
	}

	if err := cmd.Start(); err != nil {
		notify("Dictation Error", "Failed to start audio recording", 3000)
		return
	}

	var pcmBuf bytes.Buffer
	started := make(chan struct{})
	doneReading := make(chan struct{})

	go func() {
		defer close(doneReading)
		audio := bufio.NewReader(stdout)
		if _, err := audio.Peek(1); err == nil {
			close(started)
			_, _ = io.Copy(&pcmBuf, audio)
		}
	}()

	stopIndicator := func() {}
	stopRequested := false
recording:
	for {
		select {
		case <-started:
			started = nil
			stopIndicator = startRecordingIndicator()
		case <-sigChan:
			stopRequested = true
			break recording
		case <-doneReading:
			break recording
		}
	}

	_ = cmd.Process.Signal(syscall.SIGTERM)
	stopIndicator()
	<-doneReading
	_ = cmd.Wait()
	if !stopRequested {
		notify("Dictation Error", "Microphone recording stopped unexpectedly", 3000)
		return
	}

	// 16000 Hz * 2 bytes/sample = 32000 bytes/sec. If < 8000 bytes (< 0.25s), skip.
	if pcmBuf.Len() < 8000 {
		notify("Voice Dictation", "⚠️ Audio too short", 1500)
		return
	}

	// Assemble WAV in memory
	wavData := buildWav(pcmBuf.Bytes(), 16000, 1, 16)

	// Build multipart/form-data payload in RAM
	var body bytes.Buffer
	boundary := "----WhisperBoundary"
	writeField := func(name, value string) {
		body.WriteString(fmt.Sprintf("--%s\r\nContent-Disposition: form-data; name=\"%s\"\r\n\r\n%s\r\n", boundary, name, value))
	}

	writeField("model", "whisper-large-v3-turbo")
	writeField("response_format", "text")
	writeField("temperature", "0.0")
	writeField("language", "en")

	body.WriteString(fmt.Sprintf("--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"audio.wav\"\r\nContent-Type: audio/wav\r\n\r\n", boundary))
	body.Write(wavData)
	body.WriteString(fmt.Sprintf("\r\n--%s--\r\n", boundary))

	// Transmit over pre-warmed TLS connection
	req, err := http.NewRequestWithContext(context.Background(), "POST", endpoint, &body)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)

	resp, err := client.Do(req)
	if err != nil {
		notify("Dictation Error", "API request failed", 2500)
		return
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		notify("Dictation Error", fmt.Sprintf("Groq API error (%d)", resp.StatusCode), 2500)
		return
	}

	transcription := strings.TrimSpace(string(respBytes))
	if transcription == "" {
		notify("Voice Dictation", "⚠️ No speech detected", 1500)
		return
	}

	if err := commitTranscript(target, transcription); errors.Is(err, errInputTargetLost) {
		if err := removeRecordingPid(pidFile); err != nil {
			notify("Dictation Error", "Could not release the recording shortcut", 4000)
			return
		}
		offerTranscriptCopy(transcription)
	} else if err != nil {
		notify("Dictation input", err.Error(), 4000)
	}
}

func runToggle(pidFile, gesture string, release bool) {
	lock, err := os.OpenFile(pidFile+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		notify("Dictation Error", "Failed to open the recording lock", 2500)
		return
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		notify("Dictation Error", "Failed to lock the recording state", 2500)
		return
	}

	data, err := os.ReadFile(pidFile)
	if state := strings.Fields(string(data)); err == nil && len(state) > 0 {
		if pid, err := strconv.Atoi(state[0]); err == nil && pid > 0 {
			// Check if process is still alive
			if err := syscall.Kill(pid, 0); err == nil {
				if !release || (len(state) == 2 && state[1] == gesture) {
					_ = syscall.Kill(pid, syscall.SIGINT)
				}
				return
			}
		}
		_ = os.Remove(pidFile)
	}
	if release {
		return
	}

	exe, err := os.Executable()
	if err != nil {
		notify("Dictation Error", "Failed to locate the recording executable", 2500)
		return
	}
	target, err := captureInputTarget()
	if err != nil {
		notify("Dictation input", err.Error(), 4000)
		return
	}

	// Let the recorder begin only after its PID and gesture are published.
	reader, writer, err := os.Pipe()
	if err != nil {
		notify("Dictation Error", "Failed to prepare the recording process", 2500)
		return
	}
	defer reader.Close()
	defer writer.Close()

	cmd := exec.Command(exe, "record", target, "gated")
	cmd.ExtraFiles = []*os.File{reader}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}

	if err := cmd.Start(); err != nil {
		notify("Dictation Error", "Failed to launch recording process", 2500)
		return
	}

	if err := os.WriteFile(pidFile, []byte(fmt.Sprintf("%d %s", cmd.Process.Pid, gesture)), 0600); err != nil {
		_ = cmd.Process.Kill()
		_ = os.Remove(pidFile)
		notify("Dictation Error", "Failed to save the recording state", 2500)
		return
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		_ = os.Remove(pidFile)
		notify("Dictation Error", "Failed to start the recording process", 2500)
	}
}

func main() {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		fmt.Fprintln(os.Stderr, "groq-dictate-direct requires a desktop runtime directory")
		os.Exit(1)
	}
	pidFile := filepath.Join(runtimeDir, "groq-dictate-direct.pid")
	switch {
	case len(os.Args) == 4 && os.Args[1] == "record" && os.Args[2] != "" && os.Args[3] == "gated":
		runRecord(pidFile, os.Args[2], os.NewFile(3, "recording-start"))
	case len(os.Args) == 3 && os.Args[1] == "record" && os.Args[2] != "":
		runRecord(pidFile, os.Args[2], nil)
	case len(os.Args) == 3 && os.Args[1] == "shortcut-press" && os.Args[2] != "":
		runToggle(pidFile, os.Args[2], false)
	case len(os.Args) == 3 && os.Args[1] == "shortcut-hold-release" && os.Args[2] != "":
		runToggle(pidFile, os.Args[2], true)
	case len(os.Args) == 1 || (len(os.Args) == 2 && os.Args[1] == "toggle"):
		runToggle(pidFile, "", false)
	default:
		fmt.Fprintln(os.Stderr, "usage: groq-dictate-direct [toggle]")
		os.Exit(2)
	}
}
