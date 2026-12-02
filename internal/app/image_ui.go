package app

import (
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/helloxz/zpad/internal/images"
	"github.com/helloxz/zpad/locales"
)

// imageSiteURL is the address the dialog's token hint links to.
const imageSiteURL = "https://www.imgurl.org"

// imageDialogChrome is what the dialog's title, footer, padding and gaps
// take of its height, which the scrolling card leaves to them.
const imageDialogChrome = 130

// openImageSettings shows the dialog that says where pasted pictures go and
// what ImgURL needs. It sits beside the settings, not in them: the window
// has more settings than one dialog reads well.
func (a *App) openImageSettings() {
	a.showSettings = false
	a.aboutOpen = false
	a.imageVerifyErr = ""
	a.imageOpen = true
	a.update()
}

// imageStore is the local folder the settings name.
func (a *App) imageStore() images.Store {
	return images.Store{
		AppDir: a.SettingsDir,
		Mode:   a.Settings.ImageDirMode,
		Custom: a.Settings.ImageDir,
	}
}

// imageDocPath is the path of the active document: where a paste beside the
// document would put its picture, and what the dialog's link preview shows.
func (a *App) imageDocPath() string {
	if tab := a.activeTab(); tab != nil && tab.doc != nil {
		return tab.doc.Path
	}
	return ""
}

func (a *App) imageModal(c *ui.Context, t *ui.Theme) {
	if !a.imageOpen {
		return
	}
	width, height := c.Size()
	panelW := min(float32(560), width-40)
	if panelW < 300 {
		panelW = max(width-24, 280)
	}
	panelH := min(float32(560), height-60)
	if panelH < 300 {
		panelH = max(height-40, 280)
	}
	ui.DialogBase(c, &a.imageOpen, func(backdrop, panel ui.Element) {
		c.SetTheme(t)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.4))
		panel.Width(panelW).Padding(20).Gap(14).
			Background(t.Background).Border(1, t.Border).Radius(14).
			Shadow(0, 16, 48, 0, ui.RGBA(0, 0, 0, 0.28))
		if panelH >= 540 {
			// Enough room for every row: the dialog is as tall as its
			// content, up to the cap.
			panel.MaxHeight(panelH)
		} else {
			// A short window: the card scrolls inside the dialog rather
			// than the footer covering it.
			panel.Height(panelH)
		}
		panel.Children(func() {
			ui.Text(c, locales.ImageSettings()).FontSize(18).Bold()
			ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).MaxHeight(panelH - imageDialogChrome).
				Children(func() {
					ui.Column(c).Gap(14).FillWidth().Children(func() {
						a.imageSettingsCard(c, t)
					})
				})
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spacer(c)
				if ui.PrimaryButton(c, locales.Close()).Cursor(ui.CursorPointer).Clicked() {
					a.imageOpen = false
				}
			})
		})
	})
}

// imageSettingRow draws one row of the image dialog: the setting's name and
// its control on one line, the note across the card beneath them, so that a
// long note is read at the card's width instead of in a narrow column beside
// the control.
func (a *App) imageSettingRow(c *ui.Context, t *ui.Theme, title, description string, wide, last bool, control func()) {
	a.imageSettingRowTone(c, t, title, description, t.TextMuted, wide, last, control)
}

// imageDialogNarrow reports whether the window leaves the dialog too little
// room to keep a setting's control beside its name.
func imageDialogNarrow(c *ui.Context) bool {
	width, _ := c.Size()
	return width < 400
}

// imageSettingRowTone is imageSettingRow with the note in a color of its own,
// as a check's success or failure.
func (a *App) imageSettingRowTone(c *ui.Context, t *ui.Theme, title, description string, color ui.Color, wide, last bool, control func()) {
	row := ui.Column(c).FillWidth().Gap(t.Space(1.5)).
		Padding(t.Space(3.5), t.Space(4.5))
	if !last {
		row.BorderWidth(0, 0, 1, 0).BorderColor(t.Border)
	}
	row.Children(func() {
		// A switch or a button stays beside its name at any width; the
		// 240-wide controls move under theirs when the dialog is narrow.
		if wide && imageDialogNarrow(c) {
			ui.Text(c, title).FontSize(13).Bold()
			ui.Row(c).FillWidth().Justify(ui.End).Children(control)
		} else {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(4)).Children(func() {
				ui.Text(c, title).FontSize(13).Bold().Grow(1)
				holder := ui.Row(c).Shrink(0).Justify(ui.End).Gap(t.Space(2))
				if wide {
					holder.Width(240)
				}
				holder.Children(control)
			})
		}
		if description != "" {
			ui.Text(c, description).FontSize(12).TextColor(color).LineHeight(1.4)
		}
	})
}

// imageSettingsCard is the one card of the dialog: the switch, where a
// picture goes, and what that place needs.
func (a *App) imageSettingsCard(c *ui.Context, t *ui.Theme) {
	ui.Column(c).FillWidth().Clip().Background(t.Surface).
		Border(1, t.Border).Radius(12).Children(func() {
		a.imageSettingRow(c, t, locales.ImagePasteLabel(), locales.ImagePasteDescription(),
			false, !a.Settings.ImagePaste, func() {
				sw := ui.Switch(c, &a.Settings.ImagePaste).
					Label(locales.ImagePasteLabel()).Cursor(ui.CursorPointer)
				if sw.Changed() {
					a.saveSettings()
					a.update()
				}
			})
		if !a.Settings.ImagePaste {
			return
		}
		a.imageStorageRow(c, t)
		if a.Settings.ImageStore == "imgurl" {
			a.imageImgurlRows(c, t)
		} else {
			a.imageLocalRows(c, t)
		}
	})
}

// imageStorageRow chooses between a local folder and ImgURL, two places
// that one click tells apart.
func (a *App) imageStorageRow(c *ui.Context, t *ui.Theme) {
	index := 0
	if a.Settings.ImageStore == "imgurl" {
		index = 1
	}
	a.imageSettingRow(c, t, locales.ImageStoreLabel(), "", true, false, func() {
		seg := ui.Segmented(c, &index,
			locales.ImageStoreLocal(), locales.ImageStoreImgurl()).
			Width(240).FillEqually().
			Label(locales.ImageStoreLabel()).Cursor(ui.CursorPointer)
		if seg.Changed() {
			if index == 1 {
				a.Settings.ImageStore = "imgurl"
			} else {
				a.Settings.ImageStore = "local"
			}
			a.saveSettings()
			a.update()
		}
	})
}

// imageLocalRows are the folder a local picture goes to, the link it
// produces, and the button that opens the folder.
func (a *App) imageLocalRows(c *ui.Context, t *ui.Theme) {
	custom := a.Settings.ImageDirMode == "custom"
	a.imageSettingRow(c, t, locales.ImageDirLabel(),
		imageDirDescription(a.Settings.ImageDirMode), true, !custom, func() {
			a.selectSetting(c, t, locales.ImageDirLabel(),
				imageDirLabel(a.Settings.ImageDirMode),
				[]string{locales.ImageDirApp(), locales.ImageDirDocument(), locales.ImageDirCustom()},
				func(label string) {
					switch label {
					case locales.ImageDirDocument():
						a.Settings.ImageDirMode = "document"
					case locales.ImageDirCustom():
						a.chooseImageDir()
					default:
						a.Settings.ImageDirMode = "app"
					}
				})
		})
	if custom {
		description := a.Settings.ImageDir
		if description == "" {
			description = locales.ImageDirNone()
		}
		a.imageSettingRow(c, t, locales.ImageDirFolderLabel(), description, false, true, func() {
			if ui.Button(c, locales.ImageDirChoose()).Cursor(ui.CursorPointer).Clicked() {
				a.chooseImageDir()
			}
		})
	}
	ui.Column(c).FillWidth().Gap(t.Space(1.5)).
		Padding(t.Space(3.5), t.Space(4.5)).Children(func() {
		ui.Text(c, locales.ImageLinkLabel()).FontSize(13).Bold()
		ui.Text(c, imageLink(a.imageStore().SampleDestination(a.imageDocPath()))).
			FontSize(12).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
	})
	ui.Row(c).FillWidth().Padding(t.Space(3), t.Space(4.5)).Children(func() {
		if ui.Button(c, locales.ImageOpenFolder()).Cursor(ui.CursorPointer).Clicked() {
			a.openImagesFolder()
		}
	})
}

// imageImgurlRows are the token and its check, the album uploads go to, the
// compression option, and what the host sees.
func (a *App) imageImgurlRows(c *ui.Context, t *ui.Theme) {
	token := strings.TrimSpace(a.Settings.ImageToken)
	checked := a.imageAlbumsToken != "" && a.imageAlbumsToken == token
	description := locales.ImageTokenDescription()
	color := t.TextMuted
	switch {
	case a.imageVerifying:
		description = locales.ImageVerifying()
	case a.imageVerifyErr != "":
		description = a.imageVerifyErr
		color = t.Danger
	case checked:
		description = locales.ImageVerifyOK()
		color = t.Success
	}
	a.imageSettingRowTone(c, t, locales.ImageTokenLabel(), description, color, true, !checked,
		func() {
			in := ui.TextInput(c, &a.Settings.ImageToken).Width(150).Shrink(0).
				Label(locales.ImageTokenLabel()).
				Placeholder(locales.ImageTokenPlaceholder()).Password()
			if in.Changed() {
				if strings.TrimSpace(a.Settings.ImageToken) != a.imageAlbumsToken {
					a.imageAlbums = nil
					a.imageAlbumsToken = ""
					a.imageVerifyErr = ""
					a.Settings.ImageAlbumID = 0
				}
				a.saveSettings()
			}
			b := ui.Button(c, locales.ImageVerify()).Cursor(ui.CursorPointer)
			if a.imageVerifying {
				b.Disabled(true).DimDisabled(true)
			}
			if b.Clicked() && !a.imageVerifying {
				a.startImageVerify()
			}
		})
	if checked {
		a.imageAlbumRow(c, t)
	}
	a.imageCompressRow(c, t)
	ui.Row(c).FillWidth().Padding(t.Space(3.5), t.Space(4.5)).Children(func() {
		ui.RichText(c).FontSize(12).TextColor(t.TextMuted).LineHeight(1.4).
			Children(func() {
				ui.Text(c, locales.ImageTokenHintBefore())
				ui.Link(c, locales.ImageSiteLink(), imageSiteURL)
				ui.Text(c, locales.ImageTokenHintAfter())
			})
	})
}

func (a *App) imageAlbumRow(c *ui.Context, t *ui.Theme) {
	current := locales.ImageAlbumDefault()
	options := []string{locales.ImageAlbumDefault()}
	for _, album := range a.imageAlbums {
		options = append(options, album.Name)
		if album.ID == a.Settings.ImageAlbumID {
			current = album.Name
		}
	}
	a.imageSettingRow(c, t, locales.ImageAlbumLabel(), "", true, false, func() {
		a.selectSetting(c, t, locales.ImageAlbumLabel(), current, options,
			func(label string) {
				if label == locales.ImageAlbumDefault() {
					a.Settings.ImageAlbumID = 0
					return
				}
				for _, album := range a.imageAlbums {
					if album.Name == label {
						a.Settings.ImageAlbumID = album.ID
						return
					}
				}
			})
	})
}

// imageCompressRow asks ImgURL to shrink a picture before storing it.
func (a *App) imageCompressRow(c *ui.Context, t *ui.Theme) {
	a.imageSettingRow(c, t, locales.ImageCompressLabel(),
		locales.ImageCompressDescription(), false, false, func() {
			sw := ui.Switch(c, &a.Settings.ImageCompress).
				Label(locales.ImageCompressLabel()).Cursor(ui.CursorPointer)
			if sw.Changed() {
				a.saveSettings()
				a.update()
			}
		})
}

// chooseImageDir asks for the folder a custom store saves in, and makes it
// the one chosen. A cancelled dialog leaves the settings as they were.
func (a *App) chooseImageDir() {
	defaultPath := a.Settings.ImageDir
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       locales.ImageDirChooseTitle(),
			ButtonLabel: locales.ImageDirChoose(),
			DefaultPath: defaultPath,
			Directory:   true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		path := paths[0]
		a.onUI(func() {
			a.Settings.ImageDir = path
			a.Settings.ImageDirMode = "custom"
			a.saveSettings()
			a.update()
		})
	}()
}

// openImagesFolder shows the folder local pictures go to, making it when it
// is not there yet, so that the button works before the first paste.
func (a *App) openImagesFolder() {
	dir := a.imageStore().Folder(a.imageDocPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.SetErrorToast(locales.ImageOpenFolderFailed(), err.Error())
		return
	}
	if err := openConfigFolder(dir); err != nil {
		a.SetErrorToast(locales.ImageOpenFolderFailed(), err.Error())
	}
}

// startImageVerify checks the token with the album list: the call needs the
// account, so a token that works answers with its albums and one that does
// not with the reason.
func (a *App) startImageVerify() {
	token := strings.TrimSpace(a.Settings.ImageToken)
	if token == "" {
		a.imageVerifyErr = locales.ImageNoToken()
		a.update()
		return
	}
	if a.imageVerifying {
		return
	}
	a.imageVerifying = true
	a.imageVerifyErr = ""
	a.imageAlbums = nil
	a.imageAlbumsToken = ""
	a.update()
	go func() {
		albums, err := listImageAlbums(token)
		a.imageAlbumResults <- imageAlbumResult{token: token, albums: albums, err: err}
		a.update()
	}()
}

// imageDirLabel names a local folder choice in its drop-down.
func imageDirLabel(mode string) string {
	switch mode {
	case "document":
		return locales.ImageDirDocument()
	case "custom":
		return locales.ImageDirCustom()
	default:
		return locales.ImageDirApp()
	}
}

// imageDirDescription says what the folder choice does to the links, which
// is the part that is not obvious.
func imageDirDescription(mode string) string {
	switch mode {
	case "document":
		return locales.ImageDirDocumentDescription()
	case "custom":
		return locales.ImageDirCustomDescription()
	default:
		return locales.ImageDirAppDescription()
	}
}

// imageButton opens the dialog from the status bar, beside the preview
// button, and says while a picture is on its way. Other files have no such
// action, so the status bar shows nothing for them.
func (a *App) imageButton(c *ui.Context, t *ui.Theme, tab *Tab) {
	if tab == nil || !isMarkdownDoc(tab.doc) {
		return
	}
	if a.imageBusy > 0 {
		ui.Text(c, locales.ImageUploading()).FontSize(11).TextColor(t.Accent)
	}
	b := ui.ButtonBase(c.Key("image-settings")).Size(20, 20).Center().Radius(4).
		Label(locales.ImageSettings()).
		Tooltip(locales.ImageSettingsEllipsis()).
		Cursor(ui.CursorPointer)
	color := t.TextMuted
	if b.Hovered() {
		b.Background(t.SurfaceHover)
		color = t.Text
	}
	b.Children(func() {
		ui.Icon(c, iconImage).FontSize(13).TextColor(color)
	})
	if b.Clicked() {
		a.openImageSettings()
	}
}
