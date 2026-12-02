//go:build windows

package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The tray icon: shows whether the service answers and its version, opens
// the status page. It runs in the signed-in user's session as
// pairing-tray.exe -tray <public_url>; the service itself runs as SYSTEM
// without a desktop.

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procSetMenuDefaultItem       = user32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procRegisterWindowMessageW   = user32.NewProc("RegisterWindowMessageW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW            = shell32.NewProc("ShellExecuteW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procGetUserDefaultUILanguage = kernel32.NewProc("GetUserDefaultUILanguage")
)

const (
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmNull        = 0x0000
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007b
	wmApp         = 0x8000
	wmTray        = wmApp + 1
	wmTrayStatus  = wmApp + 2
	wmTrayBalloon = wmApp + 3

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2
	nifMsg    = 0x1
	nifIcon   = 0x2
	nifTip    = 0x4
	nifInfo   = 0x10
	niifInfo  = 0x1

	mfString    = 0x0
	mfGrayed    = 0x1
	mfSeparator = 0x800

	tpmRightButton = 0x2
	tpmReturnCmd   = 0x100

	errorAlreadyExists = 183

	cmdOpen  = 1
	cmdLog   = 2
	cmdQuit  = 3
	cmdCheck = 4
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type notifyIconData struct {
	size            uint32
	hwnd            uintptr
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            uintptr
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	timeoutVersion  uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guidItem        [16]byte
	balloonIcon     uintptr
}

// What the tray shows, from the service's /status.json.
type trayStatus struct {
	reachable bool
	version   string
	update    string
	vibepollo bool
	streams   int
}

type tray struct {
	url       string
	german    bool
	hwnd      uintptr
	taskbar   uint32
	icons     map[string]uintptr
	mu        sync.Mutex
	status    trayStatus
	added     bool
	program   string
	startedAt time.Time
	// Text of the next notification (title, message).
	balloon  [2]string
	checking bool
}

var theTray *tray

func runTray(url string) error {
	url = strings.TrimRight(url, "/")
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return errors.New("-tray needs the status page address, e.g. http://10.10.10.87:47900")
	}
	runtime.LockOSThread()

	name, _ := syscall.UTF16PtrFromString(`Local\MoonlightPairingServiceTray`)
	mutex, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if mutex == 0 {
		return fmt.Errorf("tray: %v", err)
	}
	if errno, ok := err.(syscall.Errno); ok && errno == errorAlreadyExists {
		return nil // already shown for this user
	}

	program, _ := os.Executable()
	lang, _, _ := procGetUserDefaultUILanguage.Call()
	t := &tray{
		url:       url,
		german:    lang&0x3ff == 0x07,
		icons:     map[string]uintptr{},
		program:   program,
		startedAt: time.Now(),
	}
	theTray = t
	for _, state := range []string{"ok", "update", "down"} {
		t.icons[state] = makeTrayIcon(state)
	}

	instance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("MoonlightPairingServiceTray")
	class := wndClassEx{
		wndProc:   syscall.NewCallback(trayWndProc),
		instance:  instance,
		className: className,
	}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return fmt.Errorf("tray: %v", err)
	}
	taskbarCreated, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	tb, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarCreated)))
	t.taskbar = uint32(tb)
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("tray: %v", err)
	}
	t.hwnd = hwnd
	t.show(nimAdd)

	go t.poll(mutex)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	procCloseHandle.Call(mutex)
	return nil
}

func trayWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	t := theTray
	switch {
	case message == wmTray:
		switch lParam & 0xffff {
		case wmLButtonUp:
			t.open(t.url + "/")
		case wmRButtonUp, wmContextMenu:
			t.menu()
		}
		return 0
	case message == wmTrayStatus:
		t.show(nimModify)
		return 0
	case message == wmTrayBalloon:
		t.mu.Lock()
		title, text := t.balloon[0], t.balloon[1]
		t.mu.Unlock()
		data := t.iconData()
		data.flags = nifInfo
		data.infoFlags = niifInfo
		copyUTF16(data.infoTitle[:], title)
		copyUTF16(data.info[:], text)
		procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
		return 0
	case message == uintptr(t.taskbar) && t.taskbar != 0:
		// Explorer restarted: the icon is gone.
		t.show(nimAdd)
		return 0
	case message == wmCommand:
		switch wParam & 0xffff {
		case cmdOpen:
			t.open(t.url + "/")
		case cmdCheck:
			t.checkForUpdates()
		case cmdLog:
			t.open(filepath.Join(filepath.Dir(t.program), "pairing-service.log"))
		case cmdQuit:
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case message == wmDestroy:
		data := t.iconData()
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

func (t *tray) text(de, en string) string {
	if t.german {
		return de
	}
	return en
}

func (t *tray) current() trayStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

// summary is the status line of the menu and the tooltip.
func (t *tray) summary(st trayStatus) string {
	switch {
	case !st.reachable:
		return t.text("Dienst nicht erreichbar", "Service not reachable")
	case !st.vibepollo:
		return t.text("Läuft – Vibepollo antwortet nicht", "Running – Vibepollo does not answer")
	case st.streams == 1:
		return t.text("Läuft – 1 Stream aktiv", "Running – 1 stream active")
	case st.streams > 1:
		return t.text(fmt.Sprintf("Läuft – %d Streams aktiv", st.streams), fmt.Sprintf("Running – %d streams active", st.streams))
	}
	return t.text("Läuft", "Running")
}

func (t *tray) versionLine(st trayStatus) string {
	v := st.version
	if v == "" {
		v = version
	}
	return t.text("Moonlight-Kopplungsdienst ", "Moonlight pairing service ") + v
}

func (t *tray) iconData() notifyIconData {
	data := notifyIconData{hwnd: t.hwnd, id: 1}
	data.size = uint32(unsafe.Sizeof(data))
	return data
}

func (t *tray) show(action uintptr) {
	st := t.current()
	state := "ok"
	if !st.reachable || !st.vibepollo {
		state = "down"
	} else if st.update != "" {
		state = "update"
	}
	data := t.iconData()
	data.flags = nifMsg | nifIcon | nifTip
	data.callbackMessage = wmTray
	data.icon = t.icons[state]
	tip := t.versionLine(st) + "\n" + t.summary(st)
	if st.update != "" {
		tip += "\n" + t.text("Update verfügbar: ", "Update available: ") + st.update
	}
	copyUTF16(data.tip[:], tip)
	if action == nimModify && !t.added {
		action = nimAdd
	}
	r, _, _ := procShellNotifyIconW.Call(action, uintptr(unsafe.Pointer(&data)))
	if action == nimAdd && r != 0 {
		t.added = true
	}
}

func (t *tray) menu() {
	st := t.current()
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	add := func(flags, id uintptr, label string) {
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	add(mfString|mfGrayed, 0, t.versionLine(st))
	add(mfString|mfGrayed, 0, t.summary(st))
	if st.update != "" {
		add(mfString|mfGrayed, 0, t.text("Update verfügbar: ", "Update available: ")+st.update)
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(mfString, cmdOpen, t.text("Statusseite öffnen", "Open status page"))
	if t.isChecking() {
		add(mfString|mfGrayed, 0, t.text("Suche nach Updates …", "Checking for updates…"))
	} else {
		add(mfString, cmdCheck, t.text("Nach Updates suchen", "Check for updates"))
	}
	add(mfString, cmdLog, t.text("Log anzeigen", "Show log"))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(mfString, cmdQuit, t.text("Tray-Symbol schließen", "Close tray icon"))
	procSetMenuDefaultItem.Call(menu, cmdOpen, 0)

	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	// The menu closes when clicking elsewhere only if the window is in front.
	procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd, uintptr(p.x), uintptr(p.y), 0, t.hwnd, 0)
	procPostMessageW.Call(t.hwnd, wmNull, 0, 0)
	if cmd != 0 {
		procPostMessageW.Call(t.hwnd, wmCommand, cmd, 0)
	}
}

func (t *tray) open(target string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(target)
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
}

// poll asks the service for its status every few seconds. When the service
// was updated and pairing-tray.exe rewritten, the tray starts its new
// version and ends.
func (t *tray) poll(mutex uintptr) {
	client := &http.Client{Timeout: 5 * time.Second}
	for {
		st := trayStatus{}
		if resp, err := client.Get(t.url + "/status.json"); err == nil {
			var answer struct {
				Version   string            `json:"version"`
				Update    string            `json:"update"`
				Vibepollo bool              `json:"vibepollo"`
				Running   []json.RawMessage `json:"running"`
			}
			if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&answer) == nil {
				st = trayStatus{reachable: true, version: answer.Version, update: answer.Update,
					vibepollo: answer.Vibepollo, streams: len(answer.Running)}
			}
			resp.Body.Close()
		}
		t.mu.Lock()
		changed := st != t.status
		t.status = st
		t.mu.Unlock()
		if changed {
			procPostMessageW.Call(t.hwnd, wmTrayStatus, 0, 0)
		}
		if st.version != "" && st.version != version && t.programReplaced() {
			procCloseHandle.Call(mutex)
			if exec.Command(t.program, "-tray", t.url).Start() == nil {
				procPostMessageW.Call(t.hwnd, wmCommand, cmdQuit, 0)
				return
			}
		}
		time.Sleep(5 * time.Second)
	}
}

// programReplaced tells whether pairing-tray.exe changed since this tray
// started, so starting it again runs another version.
func (t *tray) programReplaced() bool {
	info, err := os.Stat(t.program)
	return err == nil && info.ModTime().After(t.startedAt)
}

func copyUTF16(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// makeTrayIcon draws a crescent moon with a status dot: green (running),
// amber (update available), red (not reachable).
func makeTrayIcon(state string) uintptr {
	const size = 32
	dot := map[string][3]uint8{"ok": {0x2e, 0xb8, 0x5c}, "update": {0xf5, 0xa6, 0x23}, "down": {0xd9, 0x3b, 0x3b}}[state]
	moon := [3]uint8{0xdd, 0xe6, 0xf5}

	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header[0:], 40)
	binary.LittleEndian.PutUint32(header[4:], size)
	binary.LittleEndian.PutUint32(header[8:], size*2) // colour plus mask
	binary.LittleEndian.PutUint16(header[12:], 1)
	binary.LittleEndian.PutUint16(header[14:], 32)
	pixels := make([]byte, size*size*4)
	mask := make([]byte, size*size/8)

	coverage := func(x, y int, inside func(fx, fy float64) bool) float64 {
		n := 0
		for sy := 0; sy < 4; sy++ {
			for sx := 0; sx < 4; sx++ {
				if inside(float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
					n++
				}
			}
		}
		return float64(n) / 16
	}
	inCircle := func(cx, cy, r float64) func(float64, float64) bool {
		return func(x, y float64) bool { return math.Hypot(x-cx, y-cy) <= r }
	}
	moonShape := func(x, y float64) bool {
		return inCircle(14, 15, 12.5)(x, y) && !inCircle(20, 10, 10)(x, y)
	}
	// A dark rim keeps the moon visible on a light taskbar.
	moonRim := func(x, y float64) bool {
		return inCircle(14, 15, 13.8)(x, y) && !inCircle(20, 10, 8.7)(x, y)
	}
	dotOuter := inCircle(24, 24, 7.5)
	dotInner := inCircle(24, 24, 6)

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			if c := coverage(x, y, moonRim); c > 0 {
				r, g, b, a = 0x2a, 0x33, 0x44, c
			}
			if c := coverage(x, y, moonShape); c > 0 {
				r, g, b = r*(1-c)+float64(moon[0])*c, g*(1-c)+float64(moon[1])*c, b*(1-c)+float64(moon[2])*c
				a = a*(1-c) + c
			}
			// A dark ring separates the dot from the moon.
			if c := coverage(x, y, dotOuter); c > 0 {
				r, g, b = r*(1-c)+0x20*c, g*(1-c)+0x24*c, b*(1-c)+0x2c*c
				a = a*(1-c) + c
			}
			if c := coverage(x, y, dotInner); c > 0 {
				r, g, b = r*(1-c)+float64(dot[0])*c, g*(1-c)+float64(dot[1])*c, b*(1-c)+float64(dot[2])*c
			}
			// Bottom-up rows, BGRA.
			i := ((size-1-y)*size + x) * 4
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = uint8(b), uint8(g), uint8(r), uint8(a*255+0.5)
		}
	}
	data := append(append(header, pixels...), mask...)
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x00030000, size, size, 0)
	return icon
}

func (t *tray) isChecking() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.checking
}

func (t *tray) notify(title, text string) {
	t.mu.Lock()
	t.balloon = [2]string{title, text}
	t.mu.Unlock()
	procPostMessageW.Call(t.hwnd, wmTrayBalloon, 0, 0)
}

// checkForUpdates asks the service to look for a newer release now and
// tells the result in a notification.
func (t *tray) checkForUpdates() {
	t.mu.Lock()
	if t.checking {
		t.mu.Unlock()
		return
	}
	t.checking = true
	t.mu.Unlock()
	go func() {
		defer func() {
			t.mu.Lock()
			t.checking = false
			t.mu.Unlock()
		}()
		title := t.text("Moonlight-Kopplungsdienst", "Moonlight pairing service")
		req, _ := http.NewRequest(http.MethodPost, t.url+"/tray/update-check", nil)
		req.Header.Set("X-Moonfork-Tray", "1")
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			t.notify(title, t.text("Dienst nicht erreichbar.", "The service does not answer."))
			return
		}
		defer resp.Body.Close()
		var answer struct {
			Current    string `json:"current"`
			Possible   bool   `json:"possible"`
			Update     string `json:"update"`
			Installing bool   `json:"installing"`
			Error      string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&answer)
		switch {
		case resp.StatusCode != http.StatusOK:
			t.notify(title, t.text("Prüfung fehlgeschlagen: ", "Check failed: ")+answer.Error)
		case !answer.Possible:
			t.notify(title, t.text("Diese Version sucht nicht nach Updates.", "This version does not look for updates."))
		case answer.Update == "":
			t.notify(title, t.text("Du hast die neueste Version ("+answer.Current+").", "You have the newest version ("+answer.Current+")."))
		case answer.Installing:
			t.notify(title, t.text("Version "+answer.Update+" gefunden. Sie wird installiert, der Dienst startet gleich neu.",
				"Found version "+answer.Update+". Installing it; the service restarts in a moment."))
		default:
			t.notify(title, t.text("Version "+answer.Update+" ist verfügbar. Installieren auf der Statusseite.",
				"Version "+answer.Update+" is available. Install it on the status page."))
		}
	}()
}
