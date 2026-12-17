// Package web embeds the browser UI served by the sqlclient HTTP server.
package web

import "embed"

// FS contains the static frontend assets (index.html, styles.css, app.js, ...).
//
//go:embed index.html styles.css app.js suggest.js connections.js
var FS embed.FS
