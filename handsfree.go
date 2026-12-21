package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Lily and Lilly sound identical to the English recognizer. Anchoring the wake phrase keeps ordinary mentions out of the task queue.
var wakePrefix = regexp.MustCompile(`(?i)^(?:lilly|lily|open[[:space:]]*dive)(?:[[:space:][:punct:]—–]+|$)`)

func wakeCommand(phrase string) (string, bool) {
	phrase = strings.TrimSpace(phrase)
	loc := wakePrefix.FindStringIndex(phrase)
	if loc == nil {
		return "", false
	}
	rest := strings.TrimSpace(phrase[loc[1]:])
	return rest, rest != ""
}

const maxLocalWave = 16 << 20

// WinMM produces mono 16-bit samples at 16 kHz. Write the container in memory.
func monoWave(pcm []byte) []byte {
	wav := make([]byte, len(pcm)+44)
	copy(wav, "RIFF")
	put := binary.LittleEndian
	put.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	put.PutUint32(wav[16:], 16)
	put.PutUint16(wav[20:], 1)
	put.PutUint16(wav[22:], 1)
	put.PutUint32(wav[24:], 16000)
	put.PutUint32(wav[28:], 32000)
	put.PutUint16(wav[32:], 2)
	put.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	put.PutUint32(wav[40:], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav
}

func validLocalWave(wav []byte) bool {
	le := binary.LittleEndian
	if len(wav) < 44 || len(wav) > maxLocalWave || string(wav[:4]) != "RIFF" ||
		int(le.Uint32(wav[4:])) != len(wav)-8 || string(wav[8:12]) != "WAVE" {
		return false
	}
	chunks := wav[12:]
	align := 0
	audio := false
	for len(chunks) >= 8 {
		tag := string(chunks[:4])
		n := int(le.Uint32(chunks[4:8]))
		chunks = chunks[8:]
		padded := n + (n & 1)
		if n < 0 || padded > len(chunks) {
			return false
		}
		data := chunks[:n]
		switch tag {
		case "fmt ":
			if align != 0 || n < 16 || le.Uint16(data) != 1 {
				return false
			}
			channels, bits := int(le.Uint16(data[2:])), int(le.Uint16(data[14:]))
			rate := int(le.Uint32(data[4:]))
			if channels < 1 || channels > 2 || bits < 8 || bits > 32 || bits%8 != 0 || rate < 8000 || rate > 192000 {
				return false
			}
			align = channels * bits / 8
			if int(le.Uint16(data[12:])) != align || int(le.Uint32(data[8:])) != rate*align {
				return false
			}
		case "data":
			if audio || align == 0 || n == 0 || n%align != 0 {
				return false
			}
			audio = true
		}
		chunks = chunks[padded:]
	}
	return len(chunks) == 0 && audio
}

func localSpeechURL(endpoint string) (string, error) {
	suffix := "/v1/audio/transcriptions"
	if strings.HasSuffix(endpoint, "/inference") {
		endpoint = strings.TrimSuffix(endpoint, "/inference")
		suffix = "/inference"
	} else {
		endpoint = strings.TrimSuffix(endpoint, "/audio/transcriptions")
	}
	url, err := loopbackChat(endpoint)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(url, "/v1/chat/completions") + suffix, nil
}

// No system proxy and no redirects. Only the user's selected local server receives the WAV.
var localSpeechClient = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     &http.Transport{MaxResponseHeaderBytes: 16384, IdleConnTimeout: 20 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func transcribeLocal(ctx context.Context, endpoint string, wav []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	address, err := localSpeechURL(endpoint)
	if err != nil {
		return "", err
	}
	if !validLocalWave(wav) {
		return "", errors.New("choose a PCM WAV file with one or two channels, up to 16 MiB")
	}
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	if !strings.HasSuffix(address, "/inference") {
		if err := form.WriteField("model", "whisper-1"); err != nil {
			return "", err
		}
	}
	if err := form.WriteField("response_format", "json"); err != nil {
		return "", err
	}
	file, err := form.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := file.Write(wav); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, &b)
	if err != nil {
		return "", errors.New("invalid local speech server address")
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	res, err := localSpeechClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("could not reach the local speech server")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errors.New("local transcription failed. Check the server and audio format")
	}
	var response struct {
		Text string `json:"text"`
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(body) > 65536 || !utf8.Valid(body) || json.Unmarshal(body, &response) != nil {
		return "", errors.New("invalid response from local speech server")
	}
	text := strings.TrimSpace(response.Text)
	if text == "" {
		return "", errors.New("no speech detected in the audio file")
	}
	return text, nil
}
