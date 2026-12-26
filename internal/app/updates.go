package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/nya-owo/cloudy/internal/plugin"
)

// The update check and the install, which tests swap: they need a build
// with updates, and the network.
var (
	checkUpdate = func(ctx context.Context, query updateQuery) (*releaseUpdate, error) {
		if !updatesEnabled() {
			return nil, errUpdatesDisabled
		}
		return findReleaseUpdate(ctx, githubUpdateClient, query)
	}
	installUpdate  = installForkUpdate
	relaunchApp    = mygo.App.Relaunch
	openUpdateLink = mygo.Shell.OpenExternal
)

// updateState is what the update pane shows: the check under way, the update
// it found, and the download of it.
type updateState struct {
	open        bool
	checking    bool
	auto        bool // the check is the app's own, not the listener's
	checked     bool // a check finished
	up          *releaseUpdate
	err         string
	byHand      bool // the release is one only its installer goes back to
	downloading bool
	got, total  int64
	ready       bool // installed, waiting for the restart
}

// updateSources are the sources the listener may download updates from, in
// the settings, as UpdateSource holds them: the first tries GitHub and then
// each mirror, the others keep to one.
func updateSources() []struct{ source, label string } {
	sources := []struct{ source, label string }{
		{"", "自动"},
		{"github", "GitHub"},
	}
	for i, m := range updateMirrors {
		sources = append(sources, struct{ source, label string }{m, fmt.Sprintf("镜像源 %d", i+1)})
	}
	return sources
}

// updatePackageSources applies the listener's preference to the download.
// The version and checksum always come from GitHub's API.
func updatePackageSources(src string) []string {
	f := feedOf(src)
	if f.only {
		return f.mirrors
	}
	return append([]string{""}, f.mirrors...)
}

// applyUpdateSource keeps plugin downloads on the selected mirrors. The
// plugin installer tries GitHub itself before these fallback prefixes.
func (a *app) applyUpdateSource() {
	plugin.SetMirrors(feedOf(a.settings.UpdateSource).mirrors...)
}

// checkForUpdates checks for updates as the listener asked, and shows what
// it finds in the update pane.
func (a *app) checkForUpdates() {
	a.startCheck(false)
}

// startCheck checks for updates: auto for the app's own check, which tells
// the listener only when there is one, else for the listener, who sees the
// pane from the start.
func (a *app) startCheck(auto bool) {
	u := &a.update
	// Installed, the update waits for the restart: checking again would
	// find it once more, as this is still the version before, and installing
	// it again fails, its files in use. The pane says to restart.
	if u.checking || u.downloading || u.ready {
		if !auto {
			// The listener asking while the app's own check runs takes it
			// over: what it finds is offered, not installed unasked (#129).
			if u.checking {
				u.auto = false
			}
			u.open = true
			a.redraw()
		}
		return
	}
	u.checking, u.auto, u.err, u.ready = true, auto, "", false
	u.up, u.checked, u.byHand = nil, false, false
	if !auto {
		u.open = true
		a.redraw()
	}
	// Keep the candidate available if the listener takes over this check.
	// checkedUpdates only offers a rollback on a check they asked for.
	check, channel := checkUpdate, a.settings.UpdateChannel
	current, previews := appVersion(), a.settings.takesPreviews()
	query := updateQuery{current: current, arch: runtime.GOARCH, previews: previews,
		allowOlder: !previews && isPreview(current)}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		up, err := check(ctx, query)
		a.post(func() {
			if a.settings.UpdateChannel != channel {
				// The listener changed the channel meanwhile: what came is
				// the other's. Waiting for it, they get the one they chose.
				a.update.checking = false
				if a.update.open {
					a.startCheck(false)
				}
				a.redraw()
				return
			}
			a.checkedUpdates(up, err)
		})
	}()
}

// checkedUpdates applies what a check found, or why it failed.
func (a *app) checkedUpdates(up *releaseUpdate, err error) {
	u := &a.update
	if up != nil && up.Older && u.auto {
		up = nil
	}
	u.checking, u.checked, u.byHand = false, true, false
	a.settings.UpdateChecked = time.Now().Unix()
	a.settings.save()
	switch {
	case err != nil:
		u.up, u.err, u.byHand = nil, updateError(err), oldRelease(err)
	case up != nil && up.Older && crossesEngineChange(appVersion(), up.Version):
		u.up, u.err, u.byHand = up, oldReleaseMessage, true
	case up == nil:
		u.up, u.err = nil, ""
	default:
		u.up, u.err = up, ""
	}
	switch {
	case u.up != nil && u.up.portable.URL != "" && a.settings.UpdateInstall && u.auto:
		// The app's own check installs in the background, for the next
		// launch: nothing to ask. One the listener asked for offers the
		// update, for them to choose to install it now or not.
		a.installUpdate()
	case u.up != nil:
		u.open = true
	default:
		if u.auto {
			u.open = false
		}
	}
	a.redraw()
}

// installUpdate downloads the update found, and installs it.
func (a *app) installUpdate() {
	u := &a.update
	if u.up == nil || u.byHand || u.up.portable.URL == "" || u.checking || u.downloading || u.ready {
		return
	}
	u.downloading, u.err, u.got, u.total = true, "", 0, 0
	up, source := u.up, a.settings.UpdateSource
	if up.Older {
		if err := a.backupSettings(appVersion()); err != nil {
			u.downloading, u.err = false, "没能备份设置，所以没有安装："+err.Error()
			a.redraw()
			return
		}
	}
	a.redraw()
	go func() {
		err := installUpdate(up, source, func(got, total int64) {
			a.post(func() {
				a.update.got, a.update.total = got, total
				a.redraw()
			})
		})
		a.post(func() {
			u := &a.update
			u.downloading = false
			if err != nil {
				u.err = "安装失败：" + err.Error()
			} else {
				u.ready = true
				// Said at the first launch of it.
				a.settings.UpdateNotes = &updateNotes{Version: up.Version, Notes: up.Notes, Back: up.Older}
				a.settings.save()
				if !u.open {
					a.toast = "新版本已装好，下次打开软件时生效"
				}
			}
			a.redraw()
		})
	}()
}

// updateError says why a check failed, in the listener's words.
func updateError(err error) string {
	if errors.Is(err, errUpdatesDisabled) {
		return "此构建无法在应用内更新。请前往 GitHub 发布页下载。"
	}
	if oldRelease(err) {
		return oldReleaseMessage
	}
	return "无法读取 GitHub 发布列表，请检查网络后重试。"
}

const oldReleaseMessage = "回到 1.5.4 或更早的稳定版需要手动下载安装包。"

// ZIP releases have no MyGo manifest to flag the change of UI engine.
func crossesEngineChange(from, to string) bool {
	current, ok := parseUpdateVersion(from)
	target, valid := parseUpdateVersion(to)
	boundary := updateVersion{parts: [4]uint16{1, 5, 5}}
	current.preview = 0
	return ok && valid && current.compare(boundary) >= 0 && target.compare(boundary) < 0
}

// oldRelease reports whether err is of a release from before MyGo 1.0
// (Cloudy 1.5.4 and earlier), found by a listener going back from a preview:
// it lacks the signature this updater asks for (signature2), or on Linux the
// manifest (manifestName), and only its installer goes back to it.
func oldRelease(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "has no signature2") || notFound(err))
}

// autoCheckUpdates looks for updates soon after launch, and then once a day,
// while the listener asked to be told of new versions.
func (a *app) autoCheckUpdates() {
	if !a.settings.UpdateChecks || !updatesEnabled() {
		return
	}
	if last := time.Unix(a.settings.UpdateChecked, 0); time.Since(last) < 20*time.Hour {
		return
	}
	// Let the app open, and the first page load, before asking GitHub.
	time.AfterFunc(12*time.Second, func() {
		a.post(func() {
			if a.settings.UpdateChecks {
				a.startCheck(true)
			}
		})
	})
}
