// Command edisp pushes pictures from this computer to edisplay devices.
//
//	edisp devices
//	edisp push photo.jpg                 (one device: no need to name it)
//	edisp push -d kitchen -t 1h chart.png
//	edisp push -d study-nook https://example.com/cover.jpg
//	edisp push -screen                   (macOS screenshot)
//	edisp watch -d kitchen dash.png      (re-push whenever the file changes)
//	edisp clear -d kitchen
//	edisp firmware esp8266 0.1.1 firmware.bin   (offer an over-the-air update)
//
// Server and token come from -server/-token, else EDISPLAY_URL/EDISPLAY_TOKEN, else
// ~/.config/edisplay/env.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type opts struct {
	server, token, device, fit, dither string
	ttl                                time.Duration
	invert, noLevel, screen            bool
}

// env reads k from the environment, then from ~/.config/edisplay/env (KEY=value lines), then def.
func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	if home, err := os.UserHomeDir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(home, ".config", "edisplay", "env")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(line), k+"="); ok && v != "" {
					return v
				}
			}
		}
	}
	return def
}

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "help" {
		fmt.Fprint(os.Stderr, "usage: edisp devices | push [file|url|-] | watch file | clear | firmware board version file   (-h after a command lists its flags)\n")
		os.Exit(2)
	}
	cmd := os.Args[1]
	var o opts
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	fs.StringVar(&o.server, "server", env("EDISPLAY_URL", "http://localhost:8080"), "server URL ($EDISPLAY_URL)")
	fs.StringVar(&o.token, "token", env("EDISPLAY_TOKEN", ""), "admin token ($EDISPLAY_TOKEN)")
	fs.StringVar(&o.device, "d", "", "device id (optional when there is only one)")
	fs.StringVar(&o.fit, "fit", "", "contain (default), cover or stretch")
	fs.StringVar(&o.dither, "dither", "", "floyd_steinberg (default), atkinson, bayer or none")
	fs.DurationVar(&o.ttl, "t", 0, "show for this long, e.g. 30m or 2h (default: until cleared)")
	fs.BoolVar(&o.invert, "invert", false, "swap black and white")
	fs.BoolVar(&o.noLevel, "no-auto-contrast", false, "do not stretch contrast")
	fs.BoolVar(&o.screen, "screen", false, "push a screenshot (macOS)")
	_ = fs.Parse(os.Args[2:])
	o.server = strings.TrimRight(o.server, "/")

	var err error
	switch cmd {
	case "devices":
		err = devices(o)
	case "push":
		err = push(o, fs.Arg(0))
	case "watch":
		err = watch(o, fs.Arg(0))
	case "clear":
		err = clear(o)
	case "firmware":
		err = firmware(o, fs.Args())
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "edisp:", err)
		os.Exit(1)
	}
}

func call(o opts, method, path string, body []byte, ctype string) ([]byte, error) {
	req, err := http.NewRequest(method, o.server+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if o.token != "" {
		req.Header.Set("Authorization", "Bearer "+o.token)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("the server wants an admin token: set EDISPLAY_TOKEN or pass -token")
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return b, nil
}

type deviceRow struct {
	ID       string    `json:"id"`
	Profile  string    `json:"profile"`
	LastSeen time.Time `json:"last_seen"`
	Percent  *float64  `json:"battery_percent"`
	FW       string    `json:"fw_version"`
	Pushed   *struct {
		Name string `json:"name"`
	} `json:"pushed"`
}

func list(o opts) ([]deviceRow, error) {
	b, err := call(o, "GET", "/api/devices", nil, "")
	if err != nil {
		return nil, err
	}
	var rows []deviceRow
	return rows, json.Unmarshal(b, &rows)
}

func devices(o opts) error {
	rows, err := list(o)
	if err != nil {
		return err
	}
	for _, d := range rows {
		seen := "never seen"
		if d.LastSeen.Year() > 2000 {
			seen = "seen " + time.Since(d.LastSeen).Round(time.Second).String() + " ago"
		}
		extra := ""
		if d.Pushed != nil {
			extra = "  showing image: " + d.Pushed.Name
		}
		fmt.Printf("%-16s %-14s %-24s fw %-8s%s\n", d.ID, d.Profile, seen, d.FW, extra)
	}
	return nil
}

func pickDevice(o opts) (string, error) {
	if o.device != "" {
		return o.device, nil
	}
	rows, err := list(o)
	if err != nil {
		return "", err
	}
	switch len(rows) {
	case 0:
		return "", errors.New("the server has no devices yet")
	case 1:
		return rows[0].ID, nil
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return "", fmt.Errorf("several devices, pick one with -d: %s", strings.Join(ids, ", "))
}

func readSource(o opts, arg string) (data []byte, name string, err error) {
	switch {
	case o.screen:
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("edisp-%d.png", os.Getpid()))
		defer os.Remove(tmp)
		if out, e := exec.Command("screencapture", "-x", "-t", "png", tmp).CombinedOutput(); e != nil {
			return nil, "", fmt.Errorf("screencapture: %v %s", e, out)
		}
		data, err = os.ReadFile(tmp)
		return data, "screenshot", err
	case arg == "":
		return nil, "", errors.New("give a file, a URL, - for stdin, or -screen")
	case arg == "-":
		data, err = io.ReadAll(os.Stdin)
		return data, "stdin", err
	case strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://"):
		resp, e := http.Get(arg)
		if e != nil {
			return nil, "", e
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return nil, "", fmt.Errorf("%s: HTTP %d", arg, resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, 20<<20))
		name = filepath.Base(resp.Request.URL.Path)
		return data, name, err
	}
	data, err = os.ReadFile(arg)
	return data, filepath.Base(arg), err
}

func push(o opts, arg string) error {
	data, name, err := readSource(o, arg)
	if err != nil {
		return err
	}
	return send(o, data, name)
}

func send(o opts, data []byte, name string) error {
	dev, err := pickDevice(o)
	if err != nil {
		return err
	}
	q := url.Values{"name": {name}}
	for k, v := range map[string]string{"fit": o.fit, "dither": o.dither} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if o.invert {
		q.Set("invert", "1")
	}
	if o.noLevel {
		q.Set("auto_level", "0")
	}
	if o.ttl > 0 {
		q.Set("seconds", fmt.Sprint(int(o.ttl.Seconds())))
	}
	if _, err := call(o, "POST", "/api/devices/"+url.PathEscape(dev)+"/image?"+q.Encode(), data, http.DetectContentType(data)); err != nil {
		return err
	}
	until := "until cleared"
	if o.ttl > 0 {
		until = "for " + o.ttl.String()
	}
	fmt.Printf("pushed %s (%d KB) to %s %s; it shows on the device's next wake\n", name, len(data)/1024, dev, until)
	return nil
}

func watch(o opts, path string) error {
	if path == "" {
		return errors.New("watch needs a file path")
	}
	var last time.Time
	var lastSize int64
	fmt.Printf("watching %s, pushing on every change (ctrl-c to stop)\n", path)
	for {
		if st, err := os.Stat(path); err == nil && (st.ModTime() != last || st.Size() != lastSize) {
			last, lastSize = st.ModTime(), st.Size()
			time.Sleep(400 * time.Millisecond) // let the writer finish
			if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
				if err := send(o, data, filepath.Base(path)); err != nil {
					fmt.Fprintln(os.Stderr, "edisp:", err)
				}
			}
		}
		time.Sleep(time.Second)
	}
}

func clear(o opts) error {
	dev, err := pickDevice(o)
	if err != nil {
		return err
	}
	if _, err := call(o, "DELETE", "/api/devices/"+url.PathEscape(dev)+"/image", nil, ""); err != nil {
		return err
	}
	fmt.Printf("removed the pushed image from %s; its playlist resumes\n", dev)
	return nil
}

// firmware uploads an OTA image. Devices on an older version of that board update on their next wake.
func firmware(o opts, a []string) error {
	if len(a) != 3 {
		return errors.New("usage: edisp firmware <board> <version> <file.bin>")
	}
	data, err := os.ReadFile(a[2])
	if err != nil {
		return err
	}
	if _, err := call(o, "POST", "/api/firmware/"+url.PathEscape(a[0])+"/"+url.PathEscape(a[1]), data, "application/octet-stream"); err != nil {
		return err
	}
	fmt.Printf("uploaded %s %s (%d KB); devices running an older version will update on their next wake\n", a[0], a[1], len(data)/1024)
	return nil
}
