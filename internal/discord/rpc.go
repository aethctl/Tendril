package discord

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const ApplicationID = "1579861628923547650"
const assetKey = "tendril-discord-white"

type Activity struct {
	Details, State        string
	SmallAsset, SmallText string
}

type Client struct {
	enabled  atomic.Bool
	mu       sync.Mutex
	conn     net.Conn
	nonce    uint64
	assets   map[string]bool
	assetsAt time.Time
}

func paths() []string {
	roots := []string{os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("TMPDIR"), "/tmp"}
	var out []string
	for _, root := range roots {
		if root == "" {
			continue
		}
		for _, sub := range []string{"", "app/com.discordapp.Discord", "app/dev.vencord.Vesktop"} {
			for i := 0; i < 10; i++ {
				out = append(out, filepath.Join(root, sub, fmt.Sprintf("discord-ipc-%d", i)))
			}
		}
	}
	return out
}

func (c *Client) closeLocked() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}
func (c *Client) SetEnabled(enabled bool) { c.enabled.Store(enabled) }

func (c *Client) ClearDisabled() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled.Load() {
		c.clearLocked()
	}
}

func (c *Client) Close() {
	c.enabled.Store(false)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearLocked()
}

func (c *Client) clearLocked() {
	if c.conn != nil {
		_ = c.conn.SetDeadline(time.Now().Add(time.Second))
		_ = c.setActivityLocked(nil)
	}
	c.closeLocked()
}

func (c *Client) Update(ctx context.Context, presence Activity, started time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.enabled.Load() {
		return nil
	}
	if c.conn == nil {
		for _, p := range paths() {
			conn, err := net.DialTimeout("unix", p, 100*time.Millisecond)
			if err == nil {
				c.conn = conn
				break
			}
		}
		if c.conn == nil {
			return errors.New("Discord desktop client not available")
		}
		_ = c.conn.SetDeadline(time.Now().Add(3 * time.Second))
		if err := writeFrame(c.conn, 0, map[string]any{"v": 1, "client_id": ApplicationID}); err != nil {
			c.closeLocked()
			return err
		}
		if err := readReply(c.conn, ""); err != nil {
			c.closeLocked()
			return err
		}
	}
	_ = c.conn.SetDeadline(time.Now().Add(3 * time.Second))
	if ctx.Err() != nil || !c.enabled.Load() {
		return ctx.Err()
	}
	refresh := 5 * time.Minute
	if !c.assets[presence.SmallAsset] {
		refresh = 30 * time.Second
	}
	if c.assetsAt.IsZero() || time.Since(c.assetsAt) >= refresh {
		c.assetsAt = time.Now()
		if assets, err := registeredAssets(ctx); err == nil {
			c.assets = assets
		}
	}
	if ctx.Err() != nil || !c.enabled.Load() {
		return ctx.Err()
	}
	_ = c.conn.SetDeadline(time.Now().Add(3 * time.Second))
	activity := activityPayload(presence, started, c.assets)
	if err := c.setActivityLocked(activity); err != nil {
		c.closeLocked()
		return err
	}
	return nil
}

func registeredAssets(ctx context.Context) (map[string]bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://discord.com/api/v10/oauth2/applications/"+ApplicationID+"/assets?fresh="+strconv.FormatInt(time.Now().Unix()/30, 10), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	client := &http.Client{Timeout: 4 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Discord artwork lookup: %d", res.StatusCode)
	}
	var items []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&items); err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(items))
	for _, item := range items {
		names[item.Name] = true
	}
	return names, nil
}

func activityPayload(presence Activity, started time.Time, registered map[string]bool) map[string]any {
	assets := map[string]string{"large_image": assetKey, "large_text": "Tendril · Native GitHub client"}
	if presence.SmallAsset != "" && registered[presence.SmallAsset] {
		assets["small_image"], assets["small_text"] = presence.SmallAsset, presence.SmallText
	}
	return map[string]any{
		"details": presence.Details, "state": presence.State,
		"timestamps": map[string]int64{"start": started.Unix()},
		"assets":     assets, "instance": false,
	}
}

func (c *Client) setActivityLocked(activity any) error {
	c.nonce++
	nonce := strconv.FormatUint(c.nonce, 10)
	payload := map[string]any{
		"cmd": "SET_ACTIVITY", "nonce": nonce,
		"args": map[string]any{"pid": os.Getpid(), "activity": activity},
	}
	if err := writeFrame(c.conn, 1, payload); err != nil {
		return err
	}
	return readReply(c.conn, nonce)
}

func writeFrame(w io.Writer, op uint32, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	frame := make([]byte, 8+len(b))
	binary.LittleEndian.PutUint32(frame, op)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(b)))
	copy(frame[8:], b)
	for len(frame) > 0 {
		n, err := w.Write(frame)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}
func readReply(rw io.ReadWriter, nonce string) error {
	for i := 0; i < 32; i++ {
		var head [8]byte
		if _, err := io.ReadFull(rw, head[:]); err != nil {
			return err
		}
		op, n := binary.LittleEndian.Uint32(head[:]), binary.LittleEndian.Uint32(head[4:])
		if n > 1<<20 {
			return errors.New("Discord IPC frame too large")
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(rw, b); err != nil {
			return err
		}
		if op == 2 {
			return errors.New("Discord closed IPC")
		}
		if op == 3 {
			var v any
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			if err := writeFrame(rw, 4, v); err != nil {
				return err
			}
			continue
		}
		var reply struct {
			Evt   string `json:"evt"`
			Nonce string `json:"nonce"`
		}
		if err := json.Unmarshal(b, &reply); err != nil {
			return err
		}
		if reply.Evt == "ERROR" && (nonce == "" || reply.Nonce == nonce) {
			return errors.New("Discord rejected activity")
		}
		if nonce == "" && reply.Evt == "READY" || nonce != "" && reply.Nonce == nonce {
			return nil
		}
	}
	return errors.New("Discord did not acknowledge activity")
}
