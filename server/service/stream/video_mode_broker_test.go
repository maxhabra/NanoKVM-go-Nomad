package stream

import (
	"testing"

	"NanoKVM-Server/common"
)

func TestVideoModeBrokerCoalescesAndUnsubscribes(t *testing.T) {
	t.Parallel()

	broker := NewVideoModeBroker()
	subscription := broker.Subscribe()

	broker.Publish()
	broker.Publish()

	select {
	case <-subscription.C:
	default:
		t.Fatal("expected a mode-change notification")
	}

	select {
	case <-subscription.C:
		t.Fatal("expected burst notifications to coalesce")
	default:
	}

	subscription.Close()
	broker.Publish()

	select {
	case _, ok := <-subscription.C:
		if ok {
			t.Fatal("received a notification after unsubscribe")
		}
	default:
		t.Fatal("expected unsubscribe to close the subscription")
	}
}

func TestRecoveryCannotReclaimVideoMode(t *testing.T) {
	b := NewVideoModeBroker()
	v := &common.KvmVision{}
	if b.join(v, common.STREAM_TYPE_H265_DIRECT, "paused") {
		t.Fatal("paused viewer chose the startup mode")
	}
	if !b.join(v, common.STREAM_TYPE_H265_WEBRTC, "1") {
		t.Fatal("failed to restore active mode after restart")
	}
	b.join(v, common.STREAM_TYPE_H264_DIRECT, "")
	sub := b.Subscribe()
	defer sub.Close()
	for _, mode := range []uint8{common.STREAM_TYPE_H265_WEBRTC, common.STREAM_TYPE_H264_WEBRTC, common.STREAM_TYPE_H265_DIRECT} {
		if b.join(v, mode, "1") || v.StreamType() != common.STREAM_TYPE_H264_DIRECT {
			t.Fatalf("retry stole the active mode: %d", mode)
		}
	}
	if !b.join(v, common.STREAM_TYPE_H264_DIRECT, "1") || len(sub.C) != 0 {
		t.Fatal("same-mode retry must be passive")
	}
	if !b.join(v, common.STREAM_TYPE_H265_WEBRTC, "") || len(sub.C) != 1 {
		t.Fatal("explicit selection should still switch modes")
	}
}
