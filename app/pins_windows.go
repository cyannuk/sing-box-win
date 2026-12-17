//go:build windows

package app

import (
	"context"
	"sync"

	"github.com/cyannuk/sing-box-win/importer"
)

// resolvePins converts the certificate pins (Xray "pcs") of nodes, which
// takes a TLS handshake with each such server, off the UI thread. done runs
// on the UI thread with the usable nodes and the failures ("name: error").
// Without pins it runs at once.
func (a *App) resolvePins(nodes []importer.Node, done func(nodes []importer.Node, failed []string)) {
	pinned := 0
	for _, node := range nodes {
		if len(node.CertSHA256) > 0 {
			pinned++
		}
	}
	if pinned == 0 {
		done(nodes, nil)
		return
	}
	a.logs.Append("[app] fetching server certificates to convert pcs pins")
	nodes = append([]importer.Node(nil), nodes...)
	errs := make([]error, len(nodes))
	go func() {
		var wg sync.WaitGroup
		for i := range nodes {
			if len(nodes[i].CertSHA256) == 0 {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), importer.PinTimeout)
				defer cancel()
				errs[i] = importer.ResolvePins(ctx, &nodes[i], nil)
			}()
		}
		wg.Wait()
		a.post(func() {
			var ok []importer.Node
			var failed []string
			for i, node := range nodes {
				if errs[i] != nil {
					failed = append(failed, node.Name+": "+errs[i].Error())
					continue
				}
				ok = append(ok, node)
			}
			done(ok, failed)
		})
	}()
}
