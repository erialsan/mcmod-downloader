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

func (a *App) showAddModDialog(inst domain.Instance) {
	urlEntry := widget.NewEntry()
	urlEntry.SetPlaceHolder("https://github.com/owner/repo または owner/repo")

	prereleaseCheck := widget.NewCheck("Pre-release を含める", nil)
	statusLabel := widget.NewLabel("GitHub リポジトリ URL または owner/repo を入力して「リリース取得」を押してください。")
	statusLabel.Wrapping = fyne.TextWrapWord

	showExcludedCheck := widget.NewCheck("除外されたアセットも表示", nil)

	patternEntry := widget.NewEntry()
	patternEntry.SetPlaceHolder("例: sodium-fabric-*.jar（任意）")

	var (
		dlg              dialog.Dialog
		previewOwner     string
		previewRepo      string
		visibleReleases  []domain.Release
		currentMatch     matcher.MatchResult
		visibleAssets    []matcher.AssetCandidate
		lastAutoPattern  string
		syncing          bool
		busy             bool
	)

	relSelect := widget.NewSelect(nil, nil)
	relSelect.PlaceHolder = "リリースを選択"
	assetSelect := widget.NewSelect(nil, nil)
	assetSelect.PlaceHolder = ".jar アセットを選択"

	var fetchBtn *widget.Button
	var installBtn *widget.Button

	updateInstallState := func() {
		if busy || relSelect.SelectedIndex() < 0 || assetSelect.SelectedIndex() < 0 {
			installBtn.Disable()
		} else {
			installBtn.Enable()
		}
	}

	rebuildAssetSelect := func(match matcher.MatchResult, preferAutoPattern bool) {
		syncing = true
		defer func() {
			syncing = false
			updateInstallState()
		}()

		currentMatch = match
		if match.AllFiltered && !showExcludedCheck.Checked {
			showExcludedCheck.SetChecked(true)
		}

		var options []string
		var recommendedIdx int
		visibleAssets, options, recommendedIdx = buildAssetOptions(match, showExcludedCheck.Checked)

		assetSelect.Options = options
		if len(options) == 0 {
			assetSelect.ClearSelected()
			return
		}
		if recommendedIdx < 0 {
			recommendedIdx = 0
		}
		assetSelect.SetSelectedIndex(recommendedIdx)

		if preferAutoPattern {
			suggested := matcher.SuggestPattern(visibleAssets[recommendedIdx].Asset.Name)
			if strings.TrimSpace(patternEntry.Text) == "" || patternEntry.Text == lastAutoPattern {
				patternEntry.SetText(suggested)
				lastAutoPattern = suggested
			}
		}
	}

	evaluateSelectedRelease := func(preferAutoPattern bool) {
		idx := relSelect.SelectedIndex()
		if idx < 0 || idx >= len(visibleReleases) {
			rebuildAssetSelect(matcher.MatchResult{}, false)
			return
		}
		rel := visibleReleases[idx]
		bl := a.svc.Blacklist()
		match := matcher.Match([]domain.Release{rel}, inst, &bl, true, strings.TrimSpace(patternEntry.Text))
		if match.AllFiltered {
			statusLabel.SetText("注意: ブラックリストにより全 .jar アセットが除外されたため、除外されたアセットを表示しています。")
		} else if match.Reason != "" {
			statusLabel.SetText("判定結果: " + match.Reason)
		} else {
			statusLabel.SetText("リリースとアセットを確認して「導入」を押してください。")
		}
		rebuildAssetSelect(match, preferAutoPattern)
	}

	relSelect.OnChanged = func(_ string) {
		if syncing {
			return
		}
		evaluateSelectedRelease(true)
	}

	assetSelect.OnChanged = func(_ string) {
		if syncing {
			updateInstallState()
			return
		}
		idx := assetSelect.SelectedIndex()
		if idx >= 0 && idx < len(visibleAssets) {
			suggested := matcher.SuggestPattern(visibleAssets[idx].Asset.Name)
			if strings.TrimSpace(patternEntry.Text) == "" || patternEntry.Text == lastAutoPattern {
				patternEntry.SetText(suggested)
				lastAutoPattern = suggested
			}
		}
		updateInstallState()
	}

	showExcludedCheck.OnChanged = func(_ bool) {
		if syncing {
			return
		}
		rebuildAssetSelect(currentMatch, false)
	}

	applyPreview := func(preview *manager.PreviewResult, allowPre bool) {
		previewOwner = preview.Owner
		previewRepo = preview.Repo

		visibleReleases = visibleReleases[:0]
		relOptions := make([]string, 0, len(preview.Releases))
		matchedRelIdx := -1
		for _, r := range preview.Releases {
			if r.Draft || (!allowPre && r.Prerelease) {
				continue
			}
			if preview.Match.Release != nil && r.TagName == preview.Match.Release.TagName && matchedRelIdx < 0 {
				matchedRelIdx = len(visibleReleases)
			}
			visibleReleases = append(visibleReleases, r)
			relOptions = append(relOptions, formatReleaseOption(r, ""))
		}

		syncing = true
		relSelect.Options = relOptions
		if len(relOptions) == 0 {
			relSelect.ClearSelected()
			syncing = false
			rebuildAssetSelect(matcher.MatchResult{}, false)
			statusLabel.SetText("該当するリリースがありません。Pre-release を含める設定も確認してください。")
			return
		}
		if matchedRelIdx < 0 {
			matchedRelIdx = 0
		}
		relSelect.SetSelectedIndex(matchedRelIdx)
		if preview.SuggestedPattern != "" {
			patternEntry.SetText(preview.SuggestedPattern)
			lastAutoPattern = preview.SuggestedPattern
		}
		syncing = false

		if preview.Match.AllFiltered {
			statusLabel.SetText("注意: ブラックリストにより全 .jar アセットが除外されたため、除外されたアセットを表示しています。")
		} else if preview.Match.Reason != "" {
			statusLabel.SetText(fmt.Sprintf("%s/%s: %s", preview.Owner, preview.Repo, preview.Match.Reason))
		} else {
			statusLabel.SetText(fmt.Sprintf("%s/%s のリリースを取得しました。", preview.Owner, preview.Repo))
		}
		rebuildAssetSelect(preview.Match, preview.SuggestedPattern == "")
	}

	fetchBtn = widget.NewButton("リリース取得", func() {
		rawURL := strings.TrimSpace(urlEntry.Text)
		if rawURL == "" {
			a.showError("入力エラー", fmt.Errorf("GitHub リポジトリ URL または owner/repo を入力してください"))
			return
		}
		allowPre := prereleaseCheck.Checked
		busy = true
		fetchBtn.Disable()
		updateInstallState()
		statusLabel.SetText("GitHub からリリース情報を取得中...")

		go func() {
			preview, err := a.svc.PreviewRepository(a.ctx, inst, rawURL, allowPre, "")
			fyne.Do(func() {
				busy = false
				fetchBtn.Enable()
				a.refreshRateLimit()
				if err != nil {
					statusLabel.SetText("リリース取得に失敗しました。")
					a.showError("リリース取得エラー", err)
					updateInstallState()
					return
				}
				applyPreview(preview, allowPre)
			})
		}()
	})

	installBtn = widget.NewButton("導入", func() {
		relIdx := relSelect.SelectedIndex()
		assetIdx := assetSelect.SelectedIndex()
		if relIdx < 0 || relIdx >= len(visibleReleases) || assetIdx < 0 || assetIdx >= len(visibleAssets) {
			return
		}
		selectedRel := visibleReleases[relIdx]
		selectedAsset := visibleAssets[assetIdx].Asset

		busy = true
		fetchBtn.Disable()
		updateInstallState()
		statusLabel.SetText(fmt.Sprintf("%s をダウンロード中...", selectedAsset.Name))
		a.setStatus(fmt.Sprintf("%s をダウンロード中...", selectedAsset.Name))

		a.stageAndCommitInstall(
			inst,
			selectedAsset,
			manager.CommitRequest{
				Owner:           previewOwner,
				Repo:            previewRepo,
				AllowPrerelease: prereleaseCheck.Checked,
				AssetPattern:    strings.TrimSpace(patternEntry.Text),
				Release:         selectedRel,
			},
			"互換性の警告",
			statusLabel.SetText,
			func(entry domain.ModEntry, ok bool) {
				busy = false
				fetchBtn.Enable()
				updateInstallState()
				if ok {
					a.setStatus(fmt.Sprintf("%s (%s) を導入しました", modDisplayName(entry), entry.InstalledTag))
					dlg.Hide()
				}
			},
		)
	})
	installBtn.Importance = widget.HighImportance
	installBtn.Disable()

	cancelBtn := widget.NewButton("キャンセル", func() {
		dlg.Hide()
	})

	repoRow := container.NewBorder(nil, nil, nil, fetchBtn, urlEntry)
	form := widget.NewForm(
		widget.NewFormItem("GitHub リポジトリ", repoRow),
		widget.NewFormItem("", prereleaseCheck),
		widget.NewFormItem("リリース", relSelect),
		widget.NewFormItem(".jar アセット", assetSelect),
		widget.NewFormItem("", showExcludedCheck),
		widget.NewFormItem("アセット名パターン（任意）", patternEntry),
	)

	footer := container.NewBorder(nil, nil, nil, container.NewHBox(cancelBtn, installBtn))
	body := container.NewBorder(
		container.NewVBox(statusLabel, widget.NewSeparator()),
		footer,
		nil,
		nil,
		container.NewVScroll(form),
	)

	dlg = dialog.NewCustomWithoutButtons(fmt.Sprintf("Mod を追加 - %s", inst.Name), body, a.win)
	dlg.Resize(fyne.NewSize(680, 520))
	dlg.Show()
}

func formatReleaseOption(r domain.Release, installedTag string) string {
	label := r.TagName
	if r.Name != "" && r.Name != r.TagName {
		label = fmt.Sprintf("%s (%s)", r.TagName, r.Name)
	}
	if r.Prerelease {
		label += " [Pre-release]"
	}
	if installedTag != "" && r.TagName == installedTag {
		label += " [導入中]"
	}
	return label
}

func formatCandidateLabel(c matcher.AssetCandidate, recommended bool) string {
	if c.Excluded {
		return fmt.Sprintf("%s [除外: %s]", c.Asset.Name, c.ExcludeReason)
	}
	prefix := ""
	if recommended {
		prefix = "★ 推奨: "
	}
	if len(c.Reasons) > 0 {
		return fmt.Sprintf("%s%s (スコア:%d, %s)", prefix, c.Asset.Name, c.Score, strings.Join(c.Reasons, ", "))
	}
	return fmt.Sprintf("%s%s (スコア:%d)", prefix, c.Asset.Name, c.Score)
}
