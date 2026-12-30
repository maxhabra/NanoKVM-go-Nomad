package ai

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMediaSessionHelpContractIsComplete(t *testing.T) {
	f := newObservationTest(t, nil)
	help := readDiagnostic[MediaSessionHelpResult](t, f.client, "media_session_help", "{}")
	data, err := json.Marshal(help)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, required := range []string{"nanokvm-webrtc-media/v1", "speakerReceive", "micSend", "offer", "answer", "candidate", "WebSocket", "wss", "bounded", "Barge", "media_session_close"} {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(required)) {
			t.Errorf("help contract is missing %q", required)
		}
	}
	audio := help.AudioContract
	if audio.Codec != "audio/opus" || audio.RTPClockRate != 48000 || audio.FrameDurationMS != 20 ||
		audio.SamplesPerChannelPerFrame != 960 || audio.Channels != 2 ||
		audio.DecodedPCM != (PCMContract{Format: "s16le", SampleRate: 48000, Channels: 2}) {
		t.Fatalf("wrong media format: %+v", audio)
	}
	if len(help.ControlPlane.NeverCarries) == 0 || !strings.Contains(help.DataPlane.Transport, "WebRTC") || len(f.output.writes)+len(f.requests) != 0 {
		t.Fatal("media help must separate control from transport and leave the device idle")
	}
	if help.Lifecycle.DefaultTTLSeconds != 600 || help.Lifecycle.MaximumTTLSeconds != 600 {
		t.Fatal("documented TTL must match media.DefaultTTL")
	}
}

func TestCreateMetadataMarksTokenSensitive(t *testing.T) {
	usage := newTokenUsage()
	if !usage.Opaque || !usage.Sensitive || usage.Log {
		t.Fatal("unsafe token metadata")
	}
	endpoint := newSignalingEndpoint("/api/media/audio/webrtc?media_session=secret")
	if endpoint.Transport != "websocket" || !endpoint.SameHostAsMCP || endpoint.HTTPSScheme != "wss" {
		t.Fatal("incomplete signaling metadata")
	}
}
