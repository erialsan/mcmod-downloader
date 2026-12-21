package ui

import (
	"fmt"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/erialsan/mcmod-downloader/internal/domain"
	"github.com/erialsan/mcmod-downloader/internal/installer"
	"github.com/erialsan/mcmod-downloader/internal/manager"
)

type modPane struct {
	app  *App
	root fyne.CanvasObject

	instTitle   *widget.Label
	instSub     *widget.Label
	addModBtn   *widget.Button
	checkBtn    *widget.Button
	updateAllBtn *widget.Button
	settingsBtn *widget.Button

	list       *widget.List
	emptyLabel *widget.Label

	views []manager.ModView
	busy  bool
}

func newModPane(a *App) *modPane {
	p := &modPane{app: a}

	p.instTitle = widget.NewLabelWithStyle("インスタンス未選択", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	p.instSub = widget.NewLabel("")
	p.instSub.Truncation = fyne.TextTruncateEllipsis

	p.addModBtn = widget.NewButton("＋ Mod追加", func() {
		if inst, ok := a.selectedInstance(); ok {
			a.showAddModDialog(inst)
		}
	})
	p.addModBtn.Importance = widget.HighImportance

	p.checkBtn = widget.NewButtonWithIcon("更新チェック", theme.SearchReplaceIcon(), func() {
		if inst, ok := a.selectedInstance(); ok {
			p.checkUpdates(inst)
		}
	})

	p.updateAllBtn = widget.NewButtonWithIcon("すべて更新", theme.DownloadIcon(), func() {
		if inst, ok := a.selectedInstance(); ok {
			p.updateAll(inst)
		}
	})

	p.settingsBtn = widget.NewButtonWithIcon("設定", theme.SettingsIcon(), func() {
		a.showSettingsDialog()
	})

	toolbar := container.NewHBox(p.addModBtn, p.checkBtn, p.updateAllBtn, widget.NewSeparator(), p.settingsBtn)

	p.emptyLabel = widget.NewLabel("左のリストからインスタンスを選択してください。")
	p.emptyLabel.Alignment = fyne.TextAlignCenter
	p.emptyLabel.Wrapping = fyne.TextWrapWord

	p.list = widget.NewList(
		func() int { return len(p.views) },
		func() fyne.CanvasObject {
			line1 := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			line1.Truncation = fyne.TextTruncateEllipsis
			line2 := widget.NewLabel("")
			line2.Truncation = fyne.TextTruncateEllipsis

			actBtn := widget.NewButton("更新", nil)
			actBtn.Importance = widget.HighImportance
			notesBtn := widget.NewButton("変更点", nil)
			pinBtn := widget.NewButton("固定", nil)
			detailBtn := widget.NewButton("詳細", nil)

			btns := container.NewHBox(actBtn, notesBtn, pinBtn, detailBtn)
			return container.NewBorder(nil, nil, nil, btns, container.NewVBox(line1, line2))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			v := p.views[id]
			e := v.Entry
			row := obj.(*fyne.Container)
			textBox := row.Objects[0].(*fyne.Container)
			btnBox := row.Objects[1].(*fyne.Container)

			line1 := textBox.Objects[0].(*widget.Label)
			line2 := textBox.Objects[1].(*widget.Label)

			actBtn := btnBox.Objects[0].(*widget.Button)
			notesBtn := btnBox.Objects[1].(*widget.Button)
			pinBtn := btnBox.Objects[2].(*widget.Button)
			detailBtn := btnBox.Objects[3].(*widget.Button)

			name := modDisplayName(e)
			line1.SetText(fmt.Sprintf("%s (%s/%s)  [%s]", name, e.RepoOwner, e.RepoName, formatModStatus(v)))

			curTag := e.InstalledTag
			if curTag == "" || !v.FileExists {
				curTag = "未導入"
			}
			latestTag := e.LatestTag
			if latestTag == "" {
				latestTag = "-"
			}
			sub := fmt.Sprintf("現在: %s  →  最新: %s", curTag, latestTag)
			if e.LastError != "" {
				sub += "  |  エラー: " + e.LastError
			}
			line2.SetText(sub)

			switch {
			case e.Status == domain.StatusNeedsSelection:
				actBtn.SetText("選択")
			case !v.FileExists || e.InstalledTag == "":
				actBtn.SetText("導入")
			default:
				actBtn.SetText("更新")
			}

			if e.Pinned {
				pinBtn.SetText("解除")
			} else {
				pinBtn.SetText("固定")
			}

			viewCopy := v
			actBtn.OnTapped = func() {
				if inst, ok := a.selectedInstance(); ok {
					p.updateSingleMod(inst, viewCopy)
				}
			}
			notesBtn.OnTapped = func() {
				if inst, ok := a.selectedInstance(); ok {
					a.showReleaseDialog(inst, viewCopy.Entry)
				}
			}
			pinBtn.OnTapped = func() {
				if inst, ok := a.selectedInstance(); ok {
					p.togglePin(inst, viewCopy.Entry)
				}
			}
			detailBtn.OnTapped = func() {
				if inst, ok := a.selectedInstance(); ok {
					p.showModDetailDialog(inst, viewCopy)
				}
			}

			if p.busy {
				actBtn.Disable()
			} else {
				actBtn.Enable()
			}
		},
	)

	header := container.NewVBox(
		p.instTitle,
		p.instSub,
		toolbar,
		widget.NewSeparator(),
	)
	body := container.NewStack(p.list, container.NewCenter(p.emptyLabel))
	p.root = container.NewBorder(header, nil, nil, nil, body)
	return p
}

func (p *modPane) refresh() {
	inst, ok := p.app.selectedInstance()
	if !ok {
		p.views = nil
		p.instTitle.SetText("インスタンス未選択")
		p.instSub.SetText("")
		p.emptyLabel.SetText("左のリストからインスタンスを選択してください。")
		p.emptyLabel.Show()
		p.list.Hide()
		p.updateToolbarState(false)
		p.list.Refresh()
		return
	}

	p.views = p.app.svc.ModsForInstance(inst)
	p.instTitle.SetText(inst.Name)
	p.instSub.SetText(fmt.Sprintf("MC %s / %s  |  %s",
		formatMCVersion(inst.MCVersion),
		formatLoader(inst.Loader),
		inst.ModsDir,
	))

	if len(p.views) == 0 {
		p.emptyLabel.SetText("登録された Mod はありません。\n「＋ Mod追加」から GitHub リポジトリを追加してください。")
		p.emptyLabel.Show()
		p.list.Hide()
	} else {
		p.emptyLabel.Hide()
		p.list.Show()
	}

	p.updateToolbarState(true)
	p.list.Refresh()
}

func (p *modPane) setBusy(busy bool) {
	p.busy = busy
	_, hasInst := p.app.selectedInstance()
	p.updateToolbarState(hasInst)
	p.list.Refresh()
}

func (p *modPane) updateToolbarState(hasInst bool) {
	if !hasInst || p.busy {
		p.addModBtn.Disable()
		p.checkBtn.Disable()
		p.updateAllBtn.Disable()
	} else {
		p.addModBtn.Enable()
		p.checkBtn.Enable()
		p.updateAllBtn.Enable()
	}
	p.settingsBtn.Enable()
}

func (p *modPane) checkUpdates(inst domain.Instance) {
	p.setBusy(true)
	p.app.setStatus(fmt.Sprintf("「%s」の更新をチェック中...", inst.Name))

	go func() {
		views, err := p.app.svc.CheckUpdates(p.app.ctx, inst)
		fyne.Do(func() {
			p.setBusy(false)
			p.app.refreshRateLimit()
			if err != nil {
				p.app.setStatus("更新チェックに失敗しました")
				p.app.showError("更新チェックエラー", err)
				return
			}
			p.app.refreshCurrentInstanceMods()

			updates := 0
			for _, v := range views {
				if v.Entry.Status == domain.StatusUpdateAvailable {
					updates++
				}
			}
			p.app.setStatus(fmt.Sprintf("更新チェック完了: %d 件中 %d 件に更新あり", len(views), updates))
		})
	}()
}

func (p *modPane) updateSingleMod(inst domain.Instance, v manager.ModView) {
	if v.Entry.Status == domain.StatusNeedsSelection {
		p.app.showReleaseDialog(inst, v.Entry)
		return
	}

	label := modDisplayName(v.Entry)
	p.setBusy(true)
	p.app.setStatus(fmt.Sprintf("%s を更新中...", label))

	go func() {
		outcome, err := p.app.svc.UpdateMod(p.app.ctx, inst, v.Entry.ID, false, func(dl, total int64) {
			fyne.Do(func() {
				p.app.setProgress(dl, total)
			})
		})
		fyne.Do(func() {
			p.app.hideProgress()
			p.app.refreshRateLimit()
			p.setBusy(false)
			if err != nil {
				p.app.setStatus(fmt.Sprintf("%s の更新に失敗しました", label))
				p.app.showError("更新エラー", err)
				return
			}
			p.handleUpdateOutcome(inst, label, outcome)
		})
	}()
}

func (p *modPane) handleUpdateOutcome(inst domain.Instance, label string, outcome manager.UpdateOutcome) {
	if outcome.NeedsSelection {
		p.app.refreshCurrentInstanceMods()
		p.app.setStatus(fmt.Sprintf("%s は手動でアセットを選択してください", label))
		p.app.showReleaseDialog(inst, outcome.Entry)
		return
	}

	if len(outcome.Warnings) > 0 && outcome.Staged != nil {
		rel := domain.Release{
			TagName: outcome.Entry.LatestTag,
			Body:    outcome.Entry.LatestReleaseNotes,
			HTMLURL: outcome.Entry.LatestReleaseURL,
		}
		if outcome.Release != nil {
			rel = *outcome.Release
		}
		p.app.confirmWarnings(
			fmt.Sprintf("%s の互換性警告", label),
			outcome.Warnings,
			func() {
				p.commitStagedUpdate(inst, outcome.Entry, rel, outcome.Staged)
			},
			func() {
				outcome.Staged.Cleanup()
				p.app.setStatus(fmt.Sprintf("%s の導入をキャンセルしました", label))
			},
		)
		return
	}

	p.app.refreshCurrentInstanceMods()
	if outcome.Updated {
		p.app.setStatus(fmt.Sprintf("%s を %s に更新しました", label, outcome.Entry.InstalledTag))
	} else {
		p.app.setStatus(fmt.Sprintf("%s はすでに最新です", label))
	}
}

func (p *modPane) commitStagedUpdate(inst domain.Instance, entry domain.ModEntry, rel domain.Release, staged *installer.StagedInstall) {
	label := modDisplayName(entry)
	p.setBusy(true)
	p.app.setStatus(fmt.Sprintf("%s を配置中...", label))

	go func() {
		committed, err := p.app.svc.CommitInstall(inst, manager.CommitRequest{
			ModID:           entry.ID,
			Owner:           entry.RepoOwner,
			Repo:            entry.RepoName,
			DisplayName:     entry.DisplayName,
			AllowPrerelease: entry.AllowPrerelease,
			Pinned:          entry.Pinned,
			AssetPattern:    entry.AssetPattern,
			Release:         rel,
			Staged:          staged,
		})
		fyne.Do(func() {
			p.setBusy(false)
			if err != nil {
				p.app.setStatus(fmt.Sprintf("%s の導入に失敗しました", label))
				p.app.showError("導入エラー", err)
				return
			}
			p.app.refreshCurrentInstanceMods()
			p.app.setStatus(fmt.Sprintf("%s (%s) を導入しました", label, committed.InstalledTag))
		})
	}()
}

func (p *modPane) updateAll(inst domain.Instance) {
	p.setBusy(true)
	p.app.setStatus(fmt.Sprintf("「%s」のすべての Mod を更新中...", inst.Name))

	go func() {
		report, err := p.app.svc.UpdateAll(p.app.ctx, inst, func(modName string, done, total int) {
			fyne.Do(func() {
				if modName != "" {
					p.app.setStatus(fmt.Sprintf("更新中 (%d/%d): %s", done+1, total, modName))
				}
				p.app.setProgress(int64(done), int64(total))
			})
		})
		fyne.Do(func() {
			p.setBusy(false)
			p.app.hideProgress()
			p.app.refreshRateLimit()
			p.app.refreshCurrentInstanceMods()
			if err != nil {
				p.app.setStatus("一括更新が中断されました")
				p.app.showError("一括更新エラー", err)
				return
			}
			p.app.setStatus(fmt.Sprintf("一括更新完了: %d 件更新", len(report.Updated)))
			p.showBatchUpdateSummary(report)
		})
	}()
}

func (p *modPane) showBatchUpdateSummary(r *manager.BatchUpdateReport) {
	var b strings.Builder
	fmt.Fprintf(&b, "更新完了: %d 件\n", len(r.Updated))
	for _, name := range r.Updated {
		fmt.Fprintf(&b, "  ・ %s\n", name)
	}
	fmt.Fprintf(&b, "\nピン留めスキップ: %d 件\n", len(r.SkippedPinned))
	for _, name := range r.SkippedPinned {
		fmt.Fprintf(&b, "  ・ %s\n", name)
	}
	fmt.Fprintf(&b, "\n要選択スキップ: %d 件\n", len(r.SkippedAmbiguous))
	for _, name := range r.SkippedAmbiguous {
		fmt.Fprintf(&b, "  ・ %s\n", name)
	}
	fmt.Fprintf(&b, "\n警告スキップ: %d 件\n", len(r.SkippedWarnings))
	warnNames := make([]string, 0, len(r.SkippedWarnings))
	for name := range r.SkippedWarnings {
		warnNames = append(warnNames, name)
	}
	sort.Strings(warnNames)
	for _, name := range warnNames {
		fmt.Fprintf(&b, "  ・ %s: %s\n", name, strings.Join(r.SkippedWarnings[name], " / "))
	}
	fmt.Fprintf(&b, "\n失敗: %d 件\n", len(r.Failed))
	failNames := make([]string, 0, len(r.Failed))
	for name := range r.Failed {
		failNames = append(failNames, name)
	}
	sort.Strings(failNames)
	for _, name := range failNames {
		fmt.Fprintf(&b, "  ・ %s: %v\n", name, r.Failed[name])
	}

	lbl := widget.NewLabel(strings.TrimSpace(b.String()))
	lbl.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(lbl)
	scroll.SetMinSize(fyne.NewSize(480, 300))

	d := dialog.NewCustom("一括更新の結果", "閉じる", scroll, p.app.win)
	d.Show()
}

func (p *modPane) togglePin(inst domain.Instance, e domain.ModEntry) {
	updated, err := p.app.svc.TogglePin(inst.ID, e.ID)
	if err != nil {
		p.app.showError("ピン留め切替エラー", err)
		return
	}
	p.app.refreshCurrentInstanceMods()
	if updated.Pinned {
		p.app.setStatus(fmt.Sprintf("%s をピン留めしました", modDisplayName(updated)))
	} else {
		p.app.setStatus(fmt.Sprintf("%s のピン留めを解除しました", modDisplayName(updated)))
	}
}

func (p *modPane) showModDetailDialog(inst domain.Instance, v manager.ModView) {
	e := v.Entry
	label := modDisplayName(e)

	fileName := v.ActualFileName
	if fileName == "" {
		fileName = e.InstalledFileName
	}
	if fileName == "" {
		fileName = "なし"
	} else if v.Disabled {
		fileName += " (無効)"
	}

	sha := e.InstalledSHA256
	if sha == "" {
		sha = "-"
	}

	prereleaseCheck := widget.NewCheck("Pre-release を含める", nil)
	prereleaseCheck.SetChecked(e.AllowPrerelease)

	patternEntry := widget.NewEntry()
	patternEntry.SetText(e.AssetPattern)
	patternEntry.SetPlaceHolder("例: sodium-fabric-*.jar (空欄で自動判定)")

	shaLabel := widget.NewLabel(sha)
	shaLabel.Wrapping = fyne.TextWrapBreak

	form := widget.NewForm(
		widget.NewFormItem("リポジトリ", widget.NewLabel(e.RepoOwner+"/"+e.RepoName)),
		widget.NewFormItem("導入バージョン", widget.NewLabel(nonEmptyOr(e.InstalledTag, "未導入"))),
		widget.NewFormItem("最新バージョン", widget.NewLabel(nonEmptyOr(e.LatestTag, "-"))),
		widget.NewFormItem("ファイル名", widget.NewLabel(fileName)),
		widget.NewFormItem("SHA-256", shaLabel),
		widget.NewFormItem("リリース対象", prereleaseCheck),
		widget.NewFormItem("アセットパターン", patternEntry),
	)

	var dlg dialog.Dialog

	saveBtn := widget.NewButton("保存", func() {
		if prereleaseCheck.Checked != e.AllowPrerelease {
			if _, err := p.app.svc.TogglePrerelease(inst.ID, e.ID); err != nil {
				p.app.showError("設定保存エラー", err)
				return
			}
			e.AllowPrerelease = prereleaseCheck.Checked
		}
		if strings.TrimSpace(patternEntry.Text) != e.AssetPattern {
			if _, err := p.app.svc.UpdateAssetPattern(inst.ID, e.ID, patternEntry.Text); err != nil {
				p.app.showError("パターン保存エラー", err)
				return
			}
		}
		p.app.refreshCurrentInstanceMods()
		p.app.setStatus(fmt.Sprintf("%s の設定を保存しました", label))
		dlg.Hide()
	})
	saveBtn.Importance = widget.HighImportance

	openGHBtn := widget.NewButton("GitHubで開く", func() {
		p.app.openURL(fmt.Sprintf("https://github.com/%s/%s", e.RepoOwner, e.RepoName))
	})

	deleteBtn := widget.NewButton("削除", func() {
		msg := fmt.Sprintf("「%s」を削除しますか？\nmods フォルダ内の JAR ファイルも削除されます。", label)
		dialog.ShowConfirm("Mod 削除の確認", msg, func(ok bool) {
			if !ok {
				return
			}
			if err := p.app.svc.UninstallMod(inst, e.ID); err != nil {
				p.app.showError("削除エラー", err)
				return
			}
			dlg.Hide()
			p.app.refreshCurrentInstanceMods()
			p.app.setStatus(fmt.Sprintf("%s を削除しました", label))
		}, p.app.win)
	})
	deleteBtn.Importance = widget.DangerImportance

	closeBtn := widget.NewButton("閉じる", func() {
		dlg.Hide()
	})

	footer := container.NewBorder(nil, nil,
		container.NewHBox(openGHBtn, deleteBtn),
		container.NewHBox(closeBtn, saveBtn),
	)
	content := container.NewBorder(nil, footer, nil, nil, container.NewVScroll(form))
	dlg = dialog.NewCustomWithoutButtons("Mod 詳細 - "+label, content, p.app.win)
	dlg.Resize(fyne.NewSize(560, 420))
	dlg.Show()
}

func formatModStatus(v manager.ModView) string {
	var base string
	switch v.Entry.Status {
	case domain.StatusUpToDate:
		base = "最新"
	case domain.StatusUpdateAvailable:
		base = "更新あり"
	case domain.StatusPinned:
		base = "ピン留め"
	case domain.StatusNotInstalled:
		base = "未導入"
	case domain.StatusNeedsSelection:
		base = "要選択"
	case domain.StatusError:
		base = "エラー"
	default:
		if !v.FileExists {
			base = "未導入"
		} else {
			base = "最新"
		}
	}

	if v.Disabled {
		if base == "最新" {
			return "無効(.disabled)"
		}
		return base + "・無効(.disabled)"
	}
	return base
}

func modDisplayName(e domain.ModEntry) string {
	if strings.TrimSpace(e.DisplayName) != "" {
		return e.DisplayName
	}
	return e.RepoOwner + "/" + e.RepoName
}

func nonEmptyOr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
