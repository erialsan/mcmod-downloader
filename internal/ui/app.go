package ui

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/manager"
	"github.com/erialsan/mcmod-downloader/internal/matcher"
)

const (
	appID          = "com.github.erialsan.mcmod-downloader"
	windowTitle    = "mcmod-downloader - GitHub Mod マネージャー"
	defaultWinW    = 1100
	defaultWinH    = 700
	splitOffset    = 0.28
)

// App coordinates the Fyne v2 UI around manager.Service.
type App struct {
	svc     *manager.Service
	fyneApp fyne.App
	win     fyne.Window
	jpTheme *JPTheme

	ctx    context.Context
	cancel context.CancelFunc

	instances  []domain.Instance
	modCounts  map[string]int
	selectedID string

	statusLabel *widget.Label
	progressBar *widget.ProgressBar
	rateLabel   *widget.Label

	leftPane  *instancePane
	rightPane *modPane
}

// Run starts the desktop GUI application and blocks until the window closes.
func Run(svc *manager.Service) {
	fyneApp := app.NewWithID(appID)
	a := NewApp(fyneApp, svc)
	a.win.ShowAndRun()
}

// NewApp constructs the main window and panes for both desktop execution and headless tests.
func NewApp(fyneApp fyne.App, svc *manager.Service) *App {
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		svc:       svc,
		fyneApp:   fyneApp,
		ctx:       ctx,
		cancel:    cancel,
		modCounts: map[string]int{},
	}

	a.applyTheme(svc.Config().FontPath)

	a.win = fyneApp.NewWindow(windowTitle)
	a.win.Resize(fyne.NewSize(defaultWinW, defaultWinH))
	a.win.SetOnClosed(func() {
		a.cancel()
	})

	a.statusLabel = widget.NewLabel("準備完了")
	a.statusLabel.Truncation = fyne.TextTruncateEllipsis
	a.progressBar = widget.NewProgressBar()
	a.progressBar.Hide()
	a.rateLabel = widget.NewLabel("API残: -")

	a.leftPane = newInstancePane(a)
	a.rightPane = newModPane(a)

	split := container.NewHSplit(a.leftPane.root, a.rightPane.root)
	split.SetOffset(splitOffset)

	statusBar := container.NewVBox(
		widget.NewSeparator(),
		container.NewBorder(nil, nil, nil, a.rateLabel,
			container.NewBorder(nil, nil, nil, a.progressBar, a.statusLabel),
		),
	)

	a.win.SetContent(container.NewBorder(nil, statusBar, nil, nil, split))

	a.reloadInstancesSync("")
	a.refreshRateLimit()
	return a
}

func (a *App) Window() fyne.Window {
	return a.win
}

func (a *App) Theme() *JPTheme {
	return a.jpTheme
}

func (a *App) Close() {
	a.cancel()
}

func (a *App) applyTheme(fontPath string) {
	a.jpTheme = NewJPTheme(fontPath)
	a.fyneApp.Settings().SetTheme(a.jpTheme)
}

func (a *App) selectedInstance() (domain.Instance, bool) {
	for _, inst := range a.instances {
		if inst.ID == a.selectedID {
			return inst, true
		}
	}
	return domain.Instance{}, false
}

func (a *App) reloadInstancesSync(preferID string) {
	instances, err := a.svc.DiscoverInstances()
	if err != nil {
		a.setStatus(fmt.Sprintf("インスタンス読み込み失敗: %v", err))
		return
	}
	a.applyDiscoveredInstances(instances, preferID)
}

func (a *App) reloadInstancesAsync(preferID string) {
	a.setStatus("インスタンスを再スキャン中...")
	go func() {
		instances, err := a.svc.DiscoverInstances()
		fyne.Do(func() {
			if err != nil {
				a.setStatus("再スキャンに失敗しました")
				a.showError("再スキャンエラー", err)
				return
			}
			a.applyDiscoveredInstances(instances, preferID)
			a.setStatus(fmt.Sprintf("インスタンスを %d 件検出しました", len(instances)))
		})
	}()
}

func (a *App) applyDiscoveredInstances(instances []domain.Instance, preferID string) {
	a.instances = instances
	a.refreshModCounts()

	targetID := preferID
	if targetID == "" {
		targetID = a.selectedID
	}

	selectedIdx := -1
	for i, inst := range a.instances {
		if inst.ID == targetID {
			selectedIdx = i
			break
		}
	}
	if selectedIdx < 0 && len(a.instances) > 0 {
		selectedIdx = 0
	}

	if selectedIdx >= 0 {
		a.selectedID = a.instances[selectedIdx].ID
		a.leftPane.setSelectedIndex(selectedIdx)
	} else {
		a.selectedID = ""
		a.leftPane.clearSelection()
	}

	a.leftPane.refresh()
	a.rightPane.refresh()
}

func (a *App) selectInstance(id string) {
	a.selectedID = id
	a.rightPane.refresh()
}

func (a *App) refreshModCounts() {
	counts := make(map[string]int, len(a.instances))
	for _, inst := range a.instances {
		counts[inst.ID] = len(a.svc.ModsForInstance(inst))
	}
	a.modCounts = counts
}

func (a *App) refreshCurrentInstanceMods() {
	a.refreshModCounts()
	a.leftPane.refresh()
	a.rightPane.refresh()
}

func (a *App) refreshRateLimit() {
	rl := a.svc.RateLimit()
	if !rl.Known {
		a.rateLabel.SetText("API残: -")
		return
	}
	a.rateLabel.SetText(fmt.Sprintf("API残: %d/%d", rl.Remaining, rl.Limit))
}

func (a *App) setStatus(msg string) {
	a.statusLabel.SetText(msg)
}

func (a *App) setProgress(current, total int64) {
	if total <= 0 {
		a.progressBar.Hide()
		return
	}
	a.progressBar.SetValue(min(max(float64(current)/float64(total), 0), 1))
	if a.progressBar.Hidden {
		a.progressBar.Show()
	}
}

func (a *App) hideProgress() {
	a.progressBar.SetValue(0)
	a.progressBar.Hide()
}

func (a *App) showError(title string, err error) {
	msg := widget.NewLabel(err.Error())
	msg.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustom(title, "閉じる", container.NewVScroll(msg), a.win)
	d.Resize(fyne.NewSize(460, 200))
	d.Show()
}

func (a *App) openURL(raw string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		a.showError("URLエラー", fmt.Errorf("URLを開けませんでした: %s", raw))
		return
	}
	if err := a.fyneApp.OpenURL(u); err != nil {
		a.showError("URLエラー", err)
	}
}

func (a *App) openLocalDir(dir string) {
	clean := filepath.Clean(dir)
	var raw string
	if runtime.GOOS == "windows" {
		raw = "file:///" + filepath.ToSlash(clean)
	} else {
		raw = "file://" + filepath.ToSlash(clean)
	}
	a.openURL(raw)
}

func (a *App) confirmWarnings(title string, warnings []string, onProceed func(), onCancel func()) {
	lines := make([]string, 0, len(warnings)+2)
	lines = append(lines, "JARメタデータの互換性チェックで以下の警告が見つかりました:")
	lines = append(lines, "")
	for _, w := range warnings {
		lines = append(lines, "・ "+w)
	}
	lbl := widget.NewLabel(strings.Join(lines, "\n"))
	lbl.Wrapping = fyne.TextWrapWord

	content := container.NewVScroll(lbl)
	content.SetMinSize(fyne.NewSize(460, 180))

	d := dialog.NewCustomConfirm(title, "それでも導入する", "キャンセル", content, func(ok bool) {
		if ok {
			onProceed()
			return
		}
		onCancel()
	}, a.win)
	d.Show()
}

func (a *App) stageAndCommitInstall(
	inst domain.Instance,
	asset domain.Asset,
	req manager.CommitRequest,
	warnTitle string,
	onDialogStatus func(string),
	onDone func(committed domain.ModEntry, ok bool),
) {
	go func() {
		staged, err := a.svc.PrepareInstall(a.ctx, inst, asset, func(dl, total int64) {
			fyne.Do(func() {
				a.setProgress(dl, total)
			})
		})
		fyne.Do(func() {
			a.hideProgress()
			if err != nil {
				onDialogStatus("ダウンロードに失敗しました。")
				a.setStatus("Mod 導入に失敗しました")
				a.showError("導入エラー", err)
				onDone(domain.ModEntry{}, false)
				return
			}

			commit := func() {
				req.Staged = staged
				entry, err := a.svc.CommitInstall(inst, req)
				if err != nil {
					onDialogStatus("配置に失敗しました。")
					a.showError("導入エラー", err)
					onDone(domain.ModEntry{}, false)
					return
				}
				a.refreshCurrentInstanceMods()
				onDone(entry, true)
			}

			if len(staged.Warnings) == 0 {
				commit()
				return
			}
			a.confirmWarnings(warnTitle, staged.Warnings, commit, func() {
				staged.Cleanup()
				onDialogStatus("導入をキャンセルしました。")
				a.setStatus("Mod 導入をキャンセルしました")
				onDone(domain.ModEntry{}, false)
			})
		})
	}()
}

func buildAssetOptions(match matcher.MatchResult, showExcluded bool) ([]matcher.AssetCandidate, []string, int) {
	visible := make([]matcher.AssetCandidate, 0, len(match.Candidates))
	options := make([]string, 0, len(match.Candidates))
	recommendedIdx := -1
	for _, c := range match.Candidates {
		if c.Excluded && !showExcluded {
			continue
		}
		isRec := match.Asset != nil && !c.Excluded && c.Asset.Name == match.Asset.Name
		if isRec && recommendedIdx < 0 {
			recommendedIdx = len(visible)
		}
		visible = append(visible, c)
		options = append(options, formatCandidateLabel(c, isRec))
	}
	return visible, options, recommendedIdx
}

func formatMCVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "不明"
	}
	return v
}

func formatLoader(l domain.LoaderType) string {
	if l == "" {
		return string(domain.LoaderUnknown)
	}
	return string(l)
}
