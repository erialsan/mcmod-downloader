package ui

import (
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/launcher"
)

func (a *App) showSettingsDialog() {
	cfg := a.svc.Config()
	bl := a.svc.Blacklist()

	detectedDirs := launcher.DefaultPrismDirs()
	detectedText := "(自動検出パスなし)"
	if len(detectedDirs) > 0 {
		detectedText = strings.Join(detectedDirs, "\n")
	}
	detectedLabel := widget.NewLabel(detectedText)
	detectedLabel.Wrapping = fyne.TextWrapBreak

	prismEntry := widget.NewEntry()
	prismEntry.SetText(cfg.PrismDataDir)
	prismEntry.SetPlaceHolder("空欄の場合は自動検出を使用")

	prismBrowseBtn := widget.NewButton("参照...", func() {
		dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
			if err != nil {
				a.showError("フォルダ選択エラー", err)
				return
			}
			if uri != nil {
				prismEntry.SetText(uri.Path())
			}
		}, a.win)
	})
	prismResetBtn := widget.NewButton("自動検出に戻す", func() {
		prismEntry.SetText("")
	})
	prismRow := container.NewBorder(nil, nil, nil, container.NewHBox(prismBrowseBtn, prismResetBtn), prismEntry)

	tokenEntry := widget.NewPasswordEntry()
	tokenEntry.SetText(cfg.GitHubToken)
	tokenEntry.SetPlaceHolder("ghp_... または github_pat_...（任意）")

	tokenStatusLabel := widget.NewLabel(formatTokenSource(a.svc.TokenSource()))

	kwEntry := widget.NewMultiLineEntry()
	kwEntry.SetMinRowsVisible(3)
	kwEntry.SetText(strings.Join(bl.ExcludeKeywords, "\n"))

	suffixEntry := widget.NewMultiLineEntry()
	suffixEntry.SetMinRowsVisible(3)
	suffixEntry.SetText(strings.Join(bl.ExcludeSuffixes, "\n"))

	regexEntry := widget.NewMultiLineEntry()
	regexEntry.SetMinRowsVisible(3)
	regexEntry.SetPlaceHolder("1行に1つの正規表現（例: ^.*-fabric-api.*\\.jar$）")
	regexEntry.SetText(strings.Join(bl.ExcludeRegex, "\n"))

	blPath := a.svc.BlacklistPath()
	blPathLabel := widget.NewLabel(blPath)
	blPathLabel.Wrapping = fyne.TextWrapBreak

	blResetBtn := widget.NewButton("デフォルトに戻す", func() {
		reset, err := a.svc.ResetBlacklist()
		if err != nil {
			a.showError("ブラックリスト初期化エラー", err)
			return
		}
		kwEntry.SetText(strings.Join(reset.ExcludeKeywords, "\n"))
		suffixEntry.SetText(strings.Join(reset.ExcludeSuffixes, "\n"))
		regexEntry.SetText(strings.Join(reset.ExcludeRegex, "\n"))
		a.setStatus("ブラックリストをデフォルトに戻しました")
	})

	blOpenDirBtn := widget.NewButton("フォルダを開く", func() {
		a.openLocalDir(filepath.Dir(blPath))
	})
	blActions := container.NewHBox(blResetBtn, blOpenDirBtn)

	resolvedFont := a.jpTheme.ResolvedFontPath()
	if resolvedFont == "" {
		resolvedFont = "デフォルトフォント（日本語フォント未検出）"
	}
	resolvedFontLabel := widget.NewLabel(resolvedFont)
	resolvedFontLabel.Wrapping = fyne.TextWrapBreak

	fontEntry := widget.NewEntry()
	fontEntry.SetText(cfg.FontPath)
	fontEntry.SetPlaceHolder("空欄の場合は自動検出（.ttf / .otf の絶対パス）")

	form := widget.NewForm(
		widget.NewFormItem("Prism 自動検出パス", detectedLabel),
		widget.NewFormItem("Prism データディレクトリ", prismRow),
		widget.NewFormItem("GitHub PAT", tokenEntry),
		widget.NewFormItem("トークン状態", tokenStatusLabel),
		widget.NewFormItem("除外キーワード\n(改行/カンマ区切り)", kwEntry),
		widget.NewFormItem("除外サフィックス\n(改行/カンマ区切り)", suffixEntry),
		widget.NewFormItem("除外正規表現\n(1行1パターン)", regexEntry),
		widget.NewFormItem("blacklist.json パス", blPathLabel),
		widget.NewFormItem("ブラックリスト操作", blActions),
		widget.NewFormItem("現在のフォント", resolvedFontLabel),
		widget.NewFormItem("日本語フォント上書き", fontEntry),
	)

	var dlg dialog.Dialog

	saveBtn := widget.NewButton("保存", func() {
		nextBL := config.Blacklist{
			Version:         bl.Version,
			ExcludeKeywords: parseCSVOrLines(kwEntry.Text),
			ExcludeSuffixes: parseCSVOrLines(suffixEntry.Text),
			ExcludeRegex:    parseLines(regexEntry.Text),
		}
		if err := a.svc.UpdateBlacklist(nextBL); err != nil {
			a.showError("ブラックリスト検証エラー", err)
			return
		}

		nextCfg := a.svc.Config()
		nextCfg.PrismDataDir = strings.TrimSpace(prismEntry.Text)
		nextCfg.GitHubToken = strings.TrimSpace(tokenEntry.Text)
		nextCfg.FontPath = strings.TrimSpace(fontEntry.Text)

		if err := a.svc.UpdateConfig(nextCfg); err != nil {
			a.showError("設定保存エラー", err)
			return
		}

		a.applyTheme(nextCfg.FontPath)
		a.reloadInstancesSync(a.selectedID)
		a.setStatus("設定を保存しました")
		dlg.Hide()
	})
	saveBtn.Importance = widget.HighImportance

	cancelBtn := widget.NewButton("キャンセル", func() {
		dlg.Hide()
	})

	footer := container.NewBorder(nil, nil, nil, container.NewHBox(cancelBtn, saveBtn))
	body := container.NewBorder(nil, footer, nil, nil, container.NewVScroll(form))

	dlg = dialog.NewCustomWithoutButtons("設定", body, a.win)
	dlg.Resize(fyne.NewSize(720, 620))
	dlg.Show()
}

func formatTokenSource(src string) string {
	switch src {
	case "config":
		return "設定済み（config.json）"
	case "env":
		return "環境変数 GITHUB_TOKEN"
	default:
		return "未認証（GitHub API 上限: 60回/時）"
	}
}

func parseCSVOrLines(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ','
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseLines(raw string) []string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}
