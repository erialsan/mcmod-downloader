package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/manager"
	"github.com/erialsan/mcmod-downloader/internal/matcher"
)

func (a *App) showReleaseDialog(inst domain.Instance, entry domain.ModEntry) {
	label := modDisplayName(entry)

	statusLabel := widget.NewLabel("リリース情報を読み込み中...")
	statusLabel.Truncation = fyne.TextTruncateEllipsis

	notesText := widget.NewRichTextFromMarkdown(releaseNotesMarkdown(entry.LatestReleaseNotes))
	notesText.Wrapping = fyne.TextWrapWord
	notesScroll := container.NewVScroll(notesText)

	relSelect := widget.NewSelect(nil, nil)
	relSelect.PlaceHolder = "リリースを選択"
	assetSelect := widget.NewSelect(nil, nil)
	assetSelect.PlaceHolder = ".jar アセットを選択"
	showExcludedCheck := widget.NewCheck("除外されたアセットも表示", nil)

	var (
		dlg           dialog.Dialog
		releases      []domain.Release
		currentMatch  matcher.MatchResult
		visibleAssets []matcher.AssetCandidate
		syncing       bool
		busy          bool
	)

	var installBtn *widget.Button

	updateInstallState := func() {
		if busy || relSelect.SelectedIndex() < 0 || assetSelect.SelectedIndex() < 0 {
			installBtn.Disable()
		} else {
			installBtn.Enable()
		}
	}

	rebuildAssets := func(match matcher.MatchResult) {
		syncing = true
		defer func() {
			syncing = false
			updateInstallState()
		}()

		currentMatch = match
		if match.AllFiltered && !showExcludedCheck.Checked {
			showExcludedCheck.SetChecked(true)
		}

		var opts []string
		var recIdx int
		visibleAssets, opts, recIdx = buildAssetOptions(match, showExcludedCheck.Checked)

		assetSelect.Options = opts
		if len(opts) == 0 {
			assetSelect.ClearSelected()
			return
		}
		if recIdx < 0 {
			recIdx = 0
		}
		assetSelect.SetSelectedIndex(recIdx)
	}

	selectReleaseAt := func(idx int) {
		if idx < 0 || idx >= len(releases) {
			return
		}
		rel := releases[idx]
		notesText.ParseMarkdown(releaseNotesMarkdown(rel.Body))
		notesScroll.ScrollToTop()

		bl := a.svc.Blacklist()
		match := matcher.Match([]domain.Release{rel}, inst, &bl, true, entry.AssetPattern)
		if match.AllFiltered {
			statusLabel.SetText("注意: 全 .jar アセットがブラックリストで除外されたため、除外されたアセットを表示しています。")
		} else if match.Reason != "" {
			statusLabel.SetText("アセット判定: " + match.Reason)
		} else {
			statusLabel.SetText(fmt.Sprintf("%s (%s/%s)", rel.TagName, entry.RepoOwner, entry.RepoName))
		}
		rebuildAssets(match)
	}

	relSelect.OnChanged = func(_ string) {
		if syncing {
			return
		}
		selectReleaseAt(relSelect.SelectedIndex())
	}

	assetSelect.OnChanged = func(_ string) {
		if !syncing {
			updateInstallState()
		}
	}

	showExcludedCheck.OnChanged = func(_ bool) {
		if !syncing {
			rebuildAssets(currentMatch)
		}
	}

	openGHBtn := widget.NewButton("GitHubで開く", func() {
		if idx := relSelect.SelectedIndex(); idx >= 0 && idx < len(releases) && releases[idx].HTMLURL != "" {
			a.openURL(releases[idx].HTMLURL)
			return
		}
		if entry.LatestReleaseURL != "" {
			a.openURL(entry.LatestReleaseURL)
			return
		}
		a.openURL(fmt.Sprintf("https://github.com/%s/%s/releases", entry.RepoOwner, entry.RepoName))
	})

	installBtn = widget.NewButton("このバージョンを導入", func() {
		relIdx := relSelect.SelectedIndex()
		assetIdx := assetSelect.SelectedIndex()
		if relIdx < 0 || relIdx >= len(releases) || assetIdx < 0 || assetIdx >= len(visibleAssets) {
			return
		}
		selectedRel := releases[relIdx]
		selectedAsset := visibleAssets[assetIdx].Asset

		busy = true
		updateInstallState()
		statusLabel.SetText(fmt.Sprintf("%s をダウンロード中...", selectedAsset.Name))
		a.setStatus(fmt.Sprintf("%s (%s) をダウンロード中...", label, selectedRel.TagName))

		a.stageAndCommitInstall(
			inst,
			selectedAsset,
			manager.CommitRequest{
				ModID:           entry.ID,
				Owner:           entry.RepoOwner,
				Repo:            entry.RepoName,
				DisplayName:     entry.DisplayName,
				AllowPrerelease: entry.AllowPrerelease,
				Pinned:          entry.Pinned,
				AssetPattern:    entry.AssetPattern,
				Release:         selectedRel,
			},
			fmt.Sprintf("%s の互換性警告", label),
			statusLabel.SetText,
			func(committed domain.ModEntry, ok bool) {
				busy = false
				updateInstallState()
				if ok {
					a.setStatus(fmt.Sprintf("%s を %s に変更しました", label, committed.InstalledTag))
					dlg.Hide()
				}
			},
		)
	})
	installBtn.Importance = widget.HighImportance
	installBtn.Disable()

	closeBtn := widget.NewButton("閉じる", func() {
		dlg.Hide()
	})

	controls := widget.NewForm(
		widget.NewFormItem("リリース", relSelect),
		widget.NewFormItem(".jar アセット", assetSelect),
		widget.NewFormItem("", showExcludedCheck),
	)

	top := container.NewVBox(statusLabel, controls, widget.NewSeparator())
	footer := container.NewBorder(nil, nil, openGHBtn, container.NewHBox(closeBtn, installBtn))
	body := container.NewBorder(top, footer, nil, nil, notesScroll)

	dlg = dialog.NewCustomWithoutButtons("変更点・バージョン選択 - "+label, body, a.win)
	dlg.Resize(fyne.NewSize(720, 560))
	dlg.Show()

	go func() {
		fetched, match, err := a.svc.GetModReleases(a.ctx, inst, entry.ID)
		fyne.Do(func() {
			a.refreshRateLimit()
			if err != nil {
				statusLabel.SetText("リリース一覧の取得に失敗しました（キャッシュ済みの変更点を表示中）")
				return
			}

			releases = make([]domain.Release, 0, len(fetched))
			opts := make([]string, 0, len(fetched))
			initialIdx := -1
			for _, r := range fetched {
				if r.Draft {
					continue
				}
				if match.Release != nil && r.TagName == match.Release.TagName && initialIdx < 0 {
					initialIdx = len(releases)
				}
				releases = append(releases, r)
				opts = append(opts, formatReleaseOption(r, entry.InstalledTag))
			}

			syncing = true
			relSelect.Options = opts
			if len(opts) == 0 {
				relSelect.ClearSelected()
				syncing = false
				statusLabel.SetText("リリースが見つかりませんでした。")
				return
			}
			if initialIdx < 0 {
				initialIdx = 0
			}
			relSelect.SetSelectedIndex(initialIdx)
			syncing = false

			selectReleaseAt(initialIdx)
		})
	}()
}

func releaseNotesMarkdown(body string) string {
	if strings.TrimSpace(body) == "" {
		return "リリースノートはありません。"
	}
	return body
}
