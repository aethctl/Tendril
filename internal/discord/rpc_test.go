package discord

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRPC(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "tendril-rpc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	l, err := net.Listen("unix", filepath.Join(dir, "discord-ipc-0"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	result := make(chan error, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			result <- e
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		read := func() (uint32, map[string]any, error) {
			var h [8]byte
			if _, e := io.ReadFull(c, h[:]); e != nil {
				return 0, nil, e
			}
			b := make([]byte, binary.LittleEndian.Uint32(h[4:]))
			if _, e := io.ReadFull(c, b); e != nil {
				return 0, nil, e
			}
			var p map[string]any
			e := json.Unmarshal(b, &p)
			return binary.LittleEndian.Uint32(h[:]), p, e
		}
		op, p, e := read()
		if e != nil {
			result <- e
			return
		}
		if op != 0 || p["client_id"] != ApplicationID {
			t.Errorf("handshake %v %v", op, p)
		}
		if e = writeFrame(c, 1, map[string]any{"evt": "READY"}); e != nil {
			result <- e
			return
		}
		op, p, e = read()
		if e != nil {
			result <- e
			return
		}
		if op != 1 || p["cmd"] != "SET_ACTIVITY" {
			t.Errorf("activity %v %v", op, p)
		}
		activity, _ := p["args"].(map[string]any)["activity"].(map[string]any)
		assets, _ := activity["assets"].(map[string]any)
		if activity["details"] != "Reviewing commits" || assets["large_image"] != assetKey || activity["timestamps"] == nil || activity["state"] != "History" || assets["small_image"] != "tendril-history" || assets["small_text"] != "History" {
			t.Errorf("incorrect activity: %v", activity)
		}
		if e = writeFrame(c, 1, map[string]any{"nonce": p["nonce"], "cmd": "SET_ACTIVITY"}); e != nil {
			result <- e
			return
		}
		op, p, e = read()
		if e != nil {
			result <- e
			return
		}
		if op != 1 || p["args"].(map[string]any)["activity"] != nil {
			t.Errorf("clear activity %v %v", op, p)
		}
		result <- writeFrame(c, 1, map[string]any{"nonce": p["nonce"], "cmd": "SET_ACTIVITY"})
	}()
	c := Client{assets: map[string]bool{"tendril-history": true}, assetsAt: time.Now()}
	defer c.Close()
	c.SetEnabled(true)
	if err := c.Update(context.Background(), Activity{Details: "Reviewing commits", State: "History", SmallAsset: "tendril-history", SmallText: "History"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestActivityRegisteredArtwork(t *testing.T) {
	p := Activity{Details: "Editing code with Neovim", State: "Editor · Neovim", SmallAsset: "tendril-editor", SmallText: "Neovim"}
	for _, tc := range []struct {
		assets map[string]bool
		want   string
	}{
		{nil, ""},
		{map[string]bool{p.SmallAsset: true}, p.SmallAsset},
	} {
		got := activityPayload(p, time.Unix(100, 0), tc.assets)
		assets := got["assets"].(map[string]string)
		if assets["small_image"] != tc.want || got["state"] != p.State || assets["large_image"] != assetKey {
			t.Fatalf("unexpected payload: %v", got)
		}
		if tc.want == "" {
			if _, ok := assets["small_image"]; ok {
				t.Fatal("missing artwork must be omitted")
			}
			if _, ok := assets["small_text"]; ok {
				t.Fatal("missing artwork tooltip must be omitted")
			}
		}
	}
}
