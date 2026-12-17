//go:build windows

package app

import (
	"fmt"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/importer"
	"github.com/cyannuk/sing-box-win/profile"
)

// currentProfile is the running (starting, stopping) profile, or the last
// one used when stopped.
func (a *App) currentProfile() string {
	if a.state != core.StateStopped {
		return a.profile
	}
	return a.settings.LastProfile
}

// profileNodes lists the servers of a profile for the replace submenu.
func (a *App) profileNodes(name string) ([]profile.Node, error) {
	raw, err := a.store.Load(name)
	if err != nil {
		return nil, err
	}
	resolved, err := a.store.Resolve(raw)
	if err != nil {
		return nil, err
	}
	return profile.Nodes(raw, resolved)
}

// replaceNode replaces outbound/endpoint tag of profile name with the server
// from the share link (or WireGuard .conf) in the clipboard. The profile is
// checked by the core before it is saved, and restarted when it is running.
func (a *App) replaceNode(name, tag string) {
	const caption = "Замена узла"
	text, err := a.readClipboard()
	if err != nil {
		a.tray.Notify(caption, "Буфер обмена не содержит текста.", true)
		return
	}
	result, err := importer.Parse(text)
	if err != nil {
		a.tray.Notify(caption, err.Error(), true)
		return
	}
	if result.Profile != nil || len(result.Nodes) != 1 || len(result.Skipped) > 0 {
		a.tray.Notify(caption, "В буфере обмена должна быть ровно одна ссылка (vless://, ssh://) или WireGuard .conf.", true)
		return
	}
	a.resolvePins(result.Nodes, func(nodes []importer.Node, failed []string) {
		if len(failed) > 0 {
			a.tray.Notify(caption, fmt.Sprintf("«%s» в «%s» не заменён: %s", tag, name, failed[0]), true)
			return
		}
		a.saveReplaced(name, tag, nodes[0])
	})
}

// saveReplaced writes the profile with tag replaced by node.
func (a *App) saveReplaced(name, tag string, node importer.Node) {
	const caption = "Замена узла"
	raw, err := a.store.Load(name)
	if err == nil {
		raw, err = profile.ReplaceNode(raw, tag, node)
	}
	if err == nil {
		var prepared []byte
		if prepared, _, err = a.store.Prepare(raw); err == nil {
			err = core.Check(prepared)
		}
	}
	if err == nil {
		err = a.store.Save(name, raw)
	}
	if err != nil {
		a.tray.Notify(caption, fmt.Sprintf("«%s» в «%s» не заменён: %v", tag, name, err), true)
		return
	}
	typ, _ := node.Options["type"].(string)
	a.logs.Append(fmt.Sprintf("[app] %s: %q replaced with %s %q (previous version in %s.json.bak)", name, tag, typ, node.Name, name))
	message := fmt.Sprintf("«%s» в «%s»: %s «%s»", tag, name, typ, node.Name)
	if a.state == core.StateRunning && a.profile == name {
		message += "\nПрофиль перезапускается."
		a.restart()
	}
	a.tray.Notify(caption, message, false)
}
