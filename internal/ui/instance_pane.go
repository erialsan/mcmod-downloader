package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/domain"
)

type instancePane struct {
	app           *App
	root          fyne.CanvasObject
	list          *widget.List
	emptyLabel    *widget.Label
	syncSelection bool
}

func newInstancePane(a *App) *instancePane {
	p := &instancePane{app: a}

	header := widget.NewLabelWithStyle("インスタンス", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	rescanBtn := widget.NewButtonWithIcon("再スキャン", theme.ViewRefreshIcon(), func() {
		a.reloadInstancesAsync(a.selectedID)
	})
	addBtn := widget.NewButtonWithIcon("フォルダ追加", theme.FolderNewIcon(), func() {
		a.showAddCustomDirDialog()
	})
	actions := container.NewGridWithColumns(2, rescanBtn, addBtn)

	p.emptyLabel = widget.NewLabel("インスタンスが見つかりません。\nPrism Launcher の設定を確認するか、\n「フォルダ追加」で mods フォルダを登録してください。")
	p.emptyLabel.Wrapping = fyne.TextWrapWord

	p.list = widget.NewList(
		func() int { return len(a.instances) },
		func() fyne.CanvasObject {
			title := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			title.Truncation = fyne.TextTruncateEllipsis
			sub := widget.NewLabel("")
			sub.Truncation = fyne.TextTruncateEllipsis
			delBtn := widget.NewButtonWithIcon("", theme.DeleteIcon(), nil)
			delBtn.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, nil, delBtn, container.NewVBox(title, sub))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			inst := a.instances[id]
			row := obj.(*fyne.Container)
			vbox := row.Objects[0].(*fyne.Container)
			delBtn := row.Objects[1].(*widget.Button)
			title := vbox.Objects[0].(*widget.Label)
			sub := vbox.Objects[1].(*widget.Label)

			sourceTag := "[Prism]"
			if inst.Source == "custom" {
				sourceTag = "[手動]"
			}
			title.SetText(fmt.Sprintf("%s %s", inst.Name, sourceTag))
			sub.SetText(fmt.Sprintf("MC %s / %s・Mod %d件",
				formatMCVersion(inst.MCVersion),
				formatLoader(inst.Loader),
				a.modCounts[inst.ID],
			))

			if inst.Source == "custom" {
				target := inst
				delBtn.OnTapped = func() {
					p.confirmDeleteCustomDir(target)
				}
				delBtn.Show()
			} else {
				delBtn.OnTapped = nil
				delBtn.Hide()
			}
		},
	)

	p.list.OnSelected = func(id widget.ListItemID) {
		if p.syncSelection || id < 0 || id >= len(a.instances) {
			return
		}
		a.selectInstance(a.instances[id].ID)
	}

	top := container.NewVBox(header, actions, widget.NewSeparator())
	body := container.NewStack(p.list, container.NewCenter(p.emptyLabel))
	p.root = container.NewBorder(top, nil, nil, nil, body)
	return p
}

func (p *instancePane) setSelectedIndex(idx int) {
	p.syncSelection = true
	p.list.Select(idx)
	p.syncSelection = false
}

func (p *instancePane) clearSelection() {
	p.syncSelection = true
	p.list.UnselectAll()
	p.syncSelection = false
}

func (p *instancePane) refresh() {
	if len(p.app.instances) == 0 {
		p.emptyLabel.Show()
		p.list.Hide()
	} else {
		p.emptyLabel.Hide()
		p.list.Show()
	}
	p.list.Refresh()
}

func (p *instancePane) confirmDeleteCustomDir(inst domain.Instance) {
	msg := fmt.Sprintf("手動登録フォルダ「%s」を一覧から削除しますか？\n（ディスク上の mods フォルダやファイルは削除されません）", inst.Name)
	dialog.ShowConfirm("フォルダ削除の確認", msg, func(ok bool) {
		if !ok {
			return
		}
		if err := p.app.svc.RemoveCustomDir(inst.ID); err != nil {
			p.app.showError("フォルダ削除エラー", err)
			return
		}
		prefer := p.app.selectedID
		if prefer == inst.ID {
			prefer = ""
		}
		p.app.reloadInstancesSync(prefer)
		p.app.setStatus(fmt.Sprintf("「%s」を削除しました", inst.Name))
	}, p.app.win)
}

func (a *App) showAddCustomDirDialog() {
	modsDirEntry := widget.NewEntry()
	modsDirEntry.SetPlaceHolder("/path/to/mods")

	browseBtn := widget.NewButton("参照...", func() {
		dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
			if err != nil {
				a.showError("フォルダ選択エラー", err)
				return
			}
			if uri != nil {
				modsDirEntry.SetText(uri.Path())
			}
		}, a.win)
	})
	modsDirRow := container.NewBorder(nil, nil, nil, browseBtn, modsDirEntry)

	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("空欄の場合はフォルダ名を使用")

	mcEntry := widget.NewEntry()
	mcEntry.SetPlaceHolder("例: 1.21.1")

	loaderOptions := []string{
		string(domain.LoaderFabric),
		string(domain.LoaderNeoForge),
		string(domain.LoaderForge),
		string(domain.LoaderQuilt),
		string(domain.LoaderVanilla),
		string(domain.LoaderUnknown),
	}
	loaderSelect := widget.NewSelect(loaderOptions, nil)
	loaderSelect.SetSelected(string(domain.LoaderFabric))

	form := widget.NewForm(
		widget.NewFormItem("mods フォルダ", modsDirRow),
		widget.NewFormItem("表示名", nameEntry),
		widget.NewFormItem("MC バージョン", mcEntry),
		widget.NewFormItem("ローダー", loaderSelect),
	)

	var dlg dialog.Dialog
	saveBtn := widget.NewButton("追加", func() {
		modsDir := strings.TrimSpace(modsDirEntry.Text)
		if modsDir == "" {
			a.showError("入力エラー", fmt.Errorf("mods フォルダのパスを入力してください"))
			return
		}
		cfg := config.CustomDirConfig{
			Name:      strings.TrimSpace(nameEntry.Text),
			ModsDir:   modsDir,
			MCVersion: strings.TrimSpace(mcEntry.Text),
			Loader:    domain.LoaderType(loaderSelect.Selected),
		}
		if err := a.svc.AddCustomDir(cfg); err != nil {
			a.showError("フォルダ追加エラー", err)
			return
		}
		dlg.Hide()

		a.reloadInstancesSync("")
		for _, inst := range a.instances {
			if inst.Source == "custom" && inst.ModsDir == cfg.ModsDir {
				a.applyDiscoveredInstances(a.instances, inst.ID)
				break
			}
		}
		a.setStatus("カスタムフォルダを追加しました")
	})
	saveBtn.Importance = widget.HighImportance

	cancelBtn := widget.NewButton("キャンセル", func() {
		dlg.Hide()
	})

	footer := container.NewBorder(nil, nil, nil, container.NewHBox(cancelBtn, saveBtn))
	content := container.NewBorder(nil, footer, nil, nil, form)
	dlg = dialog.NewCustomWithoutButtons("カスタム mods フォルダを追加", content, a.win)
	dlg.Resize(fyne.NewSize(520, 290))
	dlg.Show()
}
