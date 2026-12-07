// resecon-gui はメニューバー (トレイ) 常駐の GUI。デーモンの API を操作するだけ。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/Igoatyouu/resecon/internal/api"
	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
	"github.com/Igoatyouu/resecon/internal/service"
	"github.com/Igoatyouu/resecon/internal/update"
)

const (
	ctxSecond    = time.Second
	pollInterval = 2 * time.Second // ウィンドウ表示中に送受信量などを更新する間隔
)

type gui struct {
	app    fyne.App
	desk   desktop.App
	client *api.Client

	// トレイのメニューは同じオブジェクトを使い回して Items だけ差し替える。
	// Fyne はトレイ初期化完了時に最初に渡された Menu で作り直すため、
	// 毎回新しい Menu を渡すと起動直後の更新が古いメニューで上書きされる (macOS で確認)。
	menu *fyne.Menu

	status    []engine.Status // 最後に受け取った状態 (デーモンと切れている間も保持する)
	daemonErr error
	seq       uint64 // イベントを受け取るたびに増える (ポーリング結果が古くないかの判定用)
	traySig   string // 最後に描いたトレイの内容 (変化が無ければ作り直さない)
	opening   map[string]bool
	daemonOp  bool // デーモンの起動・停止を実行中 (その間は操作項目を無効にする)
	manager   *managerWindow
	editors   map[string]*profileEditor // 接続設定名 → 開いているプロパティウィンドウ (新規は含まない)
	newEditor []*profileEditor
	poll      chan struct{}

	certShown   map[string]bool // refused certificates already asked about (certPromptKey)
	certOffered bool            // the offer to turn the certificate check on was shown
	trustDone   chan<- string   // tests only: gets the profile name once a trust reached the open windows

	update         *update.Release // newer release found on GitHub (nil if none)
	updating       bool            // downloading or installing it
	updateOffered  string          // version already offered in this session (offered once)
	offerOnManager bool            // offer it when the connection manager opens next
}

func main() {
	openManager := flag.Bool("manager", false, "open the connection manager at startup")
	editName := flag.String("edit", "", "open the properties of this profile at startup")
	newProfile := flag.Bool("new", false, "open a new profile window at startup")
	autostart := flag.Bool(autostartFlag[1:], false, "started at login: stay in the tray without opening a window")
	flag.Parse()

	// 二重起動しない。既に動いていれば、そちらに接続マネージャを開いてもらって終わる
	instance, err := claimInstance()
	if errors.Is(err, errAlreadyRunning) {
		return
	}
	if err != nil {
		log.Printf("single instance: %v", err)
	}
	migrateAutostart()

	a := app.NewWithID("io.github.igoatyouu.resecon")
	a.Settings().SetTheme(newCompactTheme())
	desk, ok := a.(desktop.App)
	if !ok {
		log.Fatal("system tray is not supported on this platform")
	}
	g := &gui{app: a, desk: desk, client: api.NewClient(daemonSocket()), menu: fyne.NewMenu("resecon"), poll: make(chan struct{}, 1), editors: map[string]*profileEditor{}, opening: map[string]bool{}, certShown: map[string]bool{}}
	// 起動中にアプリをもう一度開いた (Launchpad 等) / 別の resecon-gui が起動された → 接続マネージャを出す
	onReopen = func() { fyne.Do(g.openManager) }
	if instance != nil {
		go serveInstance(instance, func() { fyne.Do(g.openManager) })
		defer instance.Close()
	}
	a.Lifecycle().SetOnStarted(func() {
		hideDock()
		// トレイの初期化完了前に設定したアイコンは反映されないことがある (macOS)。
		// 完了を知る API が無いので、起動後に少し待って描き直す
		go func() {
			time.Sleep(2 * time.Second)
			fyne.Do(func() { g.traySig = ""; g.render() })
		}()
	})
	g.render()
	go g.watch()
	go g.pollLoop()
	go g.updateLoop()
	// 手で起動したら (Launchpad・Finder・ターミナル) 接続マネージャを開く。ログイン時の自動起動ではトレイだけ
	if *openManager || (!*autostart && *editName == "" && !*newProfile) {
		g.openManager()
	}
	if *editName != "" {
		g.openEditor(*editName)
	}
	if *newProfile {
		g.openEditor("")
	}
	a.Run()
}

// watch はデーモンのイベントを購読し、切れたら再接続する。
func (g *gui) watch() {
	for {
		log.Printf("connecting to daemon (%s)", g.client.Socket)
		err := g.client.Events(context.Background(), func(st []engine.Status) {
			fyne.Do(func() {
				g.seq++
				g.apply(st)
			})
		})
		if err == nil {
			err = fmt.Errorf("connection to daemon closed")
		}
		log.Printf("daemon: %v", err)
		fyne.Do(func() {
			// 状態は消さずに保持する (再接続後に変化を通知でき、編集中の画面も「削除」扱いにならない)
			g.daemonErr = err
			g.render()
		})
		time.Sleep(3 * time.Second)
	}
}

// pollLoop はウィンドウ表示中だけ状態を取り直す (送受信量・接続時間はイベントが来ないため)。
func (g *gui) pollLoop() {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-g.poll:
		}
		visible := false
		var seq uint64
		fyne.DoAndWait(func() {
			visible = g.daemonErr == nil && ((g.manager != nil && g.manager.visible) || len(g.editors) > 0)
			seq = g.seq
		})
		if !visible {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := g.client.Status(ctx)
		cancel()
		if err == nil {
			fyne.Do(func() {
				// 取得中にイベントが来ていたら、そちらの方が新しいので捨てる
				if g.seq == seq {
					g.apply(st)
				}
			})
		}
	}
}

func (g *gui) pollNow() {
	select {
	case g.poll <- struct{}{}:
	default:
	}
}

// apply はデーモンから受け取った状態を反映する (main goroutine で呼ぶ)。
func (g *gui) apply(st []engine.Status) {
	g.notifyChanges(st)
	g.status, g.daemonErr = st, nil
	g.render()
	if g.manager != nil {
		g.manager.updateStatus(st)
	}
	g.showCertPrompts(st)
	g.offerCertCheck()
	for name, e := range g.editors {
		if findStatus(st, name) == nil {
			// 削除された。同名で作り直された接続設定に古いウィンドウを使い回さないよう外す
			delete(g.editors, name)
			e.markDeleted()
			continue
		}
		e.updateStatus(st)
	}
}

// notifyChanges は接続・切断を通知センターに出す。
func (g *gui) notifyChanges(next []engine.Status) {
	prev := map[string]engine.State{}
	for _, s := range g.status {
		prev[s.Name] = s.State
	}
	for _, s := range next {
		p, ok := prev[s.Name]
		if !ok || p == s.State {
			continue
		}
		switch {
		case s.State == engine.StateConnected:
			g.app.SendNotification(fyne.NewNotification("resecon", i18n.T("notify.connected", s.Name, s.Address)))
		case p == engine.StateConnected && s.State == engine.StateReconnecting:
			g.app.SendNotification(fyne.NewNotification("resecon", i18n.T("notify.disconnected", s.Name, s.Error)))
		}
	}
}

// traySignature はトレイに表示する内容の要約。送受信量だけの変化ではメニューを作り直さない
// (作り直すと開いているメニューが閉じたりちらついたりする)。
func (g *gui) traySignature() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%v|%v|%v|%v|%v|", g.daemonErr, autostartEnabled(), g.daemonKind(), g.daemonOp, g.autoCheckEnabled(), g.updating)
	if g.update != nil {
		b.WriteString(g.update.Version)
	}
	if g.daemonErr == nil {
		for _, s := range g.status {
			fmt.Fprintf(&b, "%s/%s/%s/%s/%s/%v/%s/%v;", s.Name, s.State, s.Mode, s.Address, s.Socks, s.Forwards, s.Error, s.Warnings)
		}
	}
	return b.String()
}

// render はトレイのメニューとアイコンを作り直す (内容が変わったときだけ)。
func (g *gui) render() {
	if g.manager != nil {
		g.manager.setDaemonError(g.daemonErr)
	}
	sig := g.traySignature()
	if sig == g.traySig {
		return
	}
	g.traySig = sig
	var items []*fyne.MenuItem
	connected := false

	if g.daemonErr != nil {
		it := fyne.NewMenuItem(i18n.T("tray.noDaemon"), nil)
		it.Disabled = true
		items = append(items, it)
	} else if len(g.status) == 0 {
		it := fyne.NewMenuItem(i18n.T("tray.noProfiles"), nil)
		it.Disabled = true
		items = append(items, it)
	}

	for _, s := range g.status {
		if g.daemonErr != nil {
			break
		}
		if s.State == engine.StateConnected {
			connected = true
		}
		label := fmt.Sprintf("%s %s — %s", stateMark[s.State], s.Name, stateLabel(s.State))
		it := fyne.NewMenuItem(label, nil)
		it.ChildMenu = g.profileMenu(s)
		items = append(items, it)
	}

	auto := fyne.NewMenuItem(i18n.T("tray.autostart"), g.toggleAutostart)
	auto.Checked = autostartEnabled()
	autoCheck := fyne.NewMenuItem(i18n.T("tray.autoUpdate"), g.toggleAutoCheck)
	autoCheck.Checked = g.autoCheckEnabled()
	checkNow := fyne.NewMenuItem(i18n.T("tray.checkUpdates"), func() { go g.checkUpdate(true) })
	checkNow.Disabled = g.updating
	items = append(items,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("tray.manager"), g.openManager),
		auto,
		fyne.NewMenuItemSeparator(),
	)
	if g.update != nil {
		up := fyne.NewMenuItem(i18n.T("tray.updateAvailable", g.update.Version), g.showUpdate)
		up.Disabled = g.updating
		items = append(items, up)
	}
	if update.Enabled() {
		items = append(items, checkNow, autoCheck)
	}
	// Fyne は最後の項目が IsQuit でないと「Quit」を勝手に足すので、GUI だけの終了を最後に置く
	quit := fyne.NewMenuItem(i18n.T("tray.quit"), g.app.Quit)
	quit.IsQuit = true
	if g.daemonKind() == daemonSystem && service.OnDemand() {
		// デーモンは launchd がソケットへの接続で起動する。終了 (Cmd+Q も) で VPN を切ってデーモンも止める
		keep := fyne.NewMenuItem(i18n.T("tray.quitKeepVPN"), g.app.Quit)
		keep.Disabled = g.daemonOp
		quit.Action = func() {
			// デーモンに届かなくても (既に止まっている等) GUI は終了する
			g.runDaemonOp(true, func() error {
				if err := g.shutdownDaemon(); err != nil {
					log.Printf("stop daemon: %v", err)
				}
				return nil
			})
		}
		quit.Disabled = g.daemonOp
		items = append(items, fyne.NewMenuItemSeparator(), keep)
	} else if kind := g.daemonKind(); kind != daemonNone {
		running := g.daemonErr == nil
		var toggle *fyne.MenuItem
		switch {
		case running:
			toggle = fyne.NewMenuItem(i18n.T("tray.daemonStop"), func() { g.stopDaemon(false) })
		case kind == daemonSystem: // 認証ダイアログが出るので「…」付き
			toggle = fyne.NewMenuItem(i18n.T("tray.daemonStartAuth"), g.startDaemon)
		default:
			toggle = fyne.NewMenuItem(i18n.T("tray.daemonStart"), g.startDaemon)
		}
		toggle.Disabled = g.daemonOp
		items = append(items, fyne.NewMenuItemSeparator(), toggle)
		if running {
			all := fyne.NewMenuItem(i18n.T("tray.quitAll"), func() { g.stopDaemon(true) })
			all.Disabled = g.daemonOp
			quit.Label = i18n.T("tray.quitKeep")
			items = append(items, all)
		}
	}
	items = append(items, quit)
	g.menu.Items = items
	g.desk.SetSystemTrayMenu(g.menu)
	if connected {
		g.desk.SetSystemTrayIcon(iconConnected)
	} else {
		g.desk.SetSystemTrayIcon(iconDisconnected)
	}
}

func (g *gui) profileMenu(s engine.Status) *fyne.Menu {
	var items []*fyne.MenuItem
	info := func(text string) {
		it := fyne.NewMenuItem(text, nil)
		it.Disabled = true
		items = append(items, it)
	}
	info(i18n.T("tray.mode", s.Mode))
	if s.Address != "" {
		info(i18n.T("tray.address", s.Address))
	}
	if s.Socks != "" {
		info(i18n.T("tray.socks", s.Socks))
	}
	for _, f := range s.Forwards {
		info(i18n.T("tray.forward", f))
	}
	if s.Error != "" {
		info(i18n.T("tray.error", s.Error))
	}
	for _, w := range s.Warnings {
		info(i18n.T("tray.warning", w))
	}
	items = append(items, fyne.NewMenuItemSeparator())
	name := s.Name
	if isActive(s.State) {
		items = append(items, fyne.NewMenuItem(i18n.T("btn.disconnect"), func() { g.disconnect(name) }))
	} else {
		items = append(items, fyne.NewMenuItem(i18n.T("btn.connect"), func() { g.connect(name) }))
	}
	items = append(items, fyne.NewMenuItem(i18n.T("tray.properties"), func() { g.openEditor(name) }))
	return fyne.NewMenu(s.Name, items...)
}

// toggleAutostart はログイン時の自動起動を切り替える。
func (g *gui) toggleAutostart() {
	if err := setAutostart(!autostartEnabled()); err != nil {
		g.app.SendNotification(fyne.NewNotification("resecon", err.Error()))
	}
	g.render()
}

func (g *gui) connect(name string) {
	if name == "" {
		return
	}
	// A profile that does not save its password (ask_password) needs it to connect
	if st := findStatus(g.status, name); st != nil && st.AskPassword && !isActive(st.State) {
		g.askPassword(name, func(password string) {
			g.call(func(ctx context.Context) error { return g.client.Connect(ctx, name, password) })
		})
		return
	}
	g.call(func(ctx context.Context) error { return g.client.Connect(ctx, name, "") })
}

func (g *gui) disconnect(name string) {
	if name != "" {
		g.call(func(ctx context.Context) error { return g.client.Disconnect(ctx, name) })
	}
}

// call は API をバックグラウンドで呼び、失敗したら通知する。
func (g *gui) call(f func(ctx context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := f(ctx); err != nil {
			fyne.Do(func() {
				g.app.SendNotification(fyne.NewNotification("resecon", err.Error()))
			})
		}
	}()
}

// openEditor は接続設定のプロパティウィンドウを開く。name が "" なら新規作成。
// 同じ接続設定のウィンドウが既に開いていれば前面に出す。
func (g *gui) openEditor(name string) {
	if name == "" {
		e := newProfileEditor(g, nil)
		g.newEditor = append(g.newEditor, e)
		e.show()
		return
	}
	if e, ok := g.editors[name]; ok {
		e.show()
		return
	}
	if g.opening[name] {
		return
	}
	g.opening[name] = true
	// デーモンの応答待ちで UI を止めないよう、取得はバックグラウンドで行う
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ps, err := g.client.Profiles(ctx)
		fyne.Do(func() {
			delete(g.opening, name)
			if err != nil {
				g.app.SendNotification(fyne.NewNotification("resecon", err.Error()))
				return
			}
			if e, ok := g.editors[name]; ok {
				e.show()
				return
			}
			for _, p := range ps {
				if p.Name == name {
					e := newProfileEditor(g, &p)
					g.editors[name] = e
					e.show()
					return
				}
			}
		})
	}()
}

func (g *gui) closeEditor(e *profileEditor) {
	delete(g.editors, e.origName())
	for i, x := range g.newEditor {
		if x == e {
			g.newEditor = append(g.newEditor[:i], g.newEditor[i+1:]...)
			break
		}
	}
}

func (g *gui) openManager() {
	g.showManagerWindow()
	if g.offerOnManager {
		g.showUpdate()
	}
	g.offerCertCheck()
}

func (g *gui) showManagerWindow() {
	if g.manager == nil {
		g.manager = newManagerWindow(g)
		g.manager.updateStatus(g.status)
	}
	g.manager.show()
}
