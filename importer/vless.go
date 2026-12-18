package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"github.com/sagernet/sing-box/option"
)

// ParseVLESS parses the Xray-style share link
// vless://uuid@host:port?type=..&security=..#name.
func ParseVLESS(link string) (Node, error) {
	link, name := splitName(link)
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, err
	}
	if u.User == nil || u.User.Username() == "" {
		return Node{}, errors.New("missing uuid")
	}
	host := u.Hostname()
	if host == "" {
		return Node{}, errors.New("missing host")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 || port > 65535 {
		return Node{}, errors.New("missing or invalid port")
	}
	query := u.Query()
	options := map[string]any{
		"type":        "vless",
		"server":      host,
		"server_port": port,
		"uuid":        u.User.Username(),
	}
	if encryption := query.Get("encryption"); encryption != "" && encryption != "none" {
		options["encryption"] = encryption
	}
	setString(options, "flow", query.Get("flow"))
	if strings.EqualFold(query.Get("packetEncoding"), "none") {
		options["packet_encoding"] = ""
	} else if pe := query.Get("packetEncoding"); pe != "" {
		options["packet_encoding"] = pe
	}

	tls, err := vlessTLS(query)
	if err != nil {
		return Node{}, err
	}
	if tls != nil {
		options["tls"] = tls
	}
	transport, err := vlessTransport(query)
	if err != nil {
		return Node{}, err
	}
	if transport != nil {
		options["transport"] = transport
	}
	var pins [][]byte
	// REALITY authenticates the server by its own key; Xray ignores pcs there.
	if pcs := query.Get("pcs"); pcs != "" && !strings.EqualFold(query.Get("security"), "reality") {
		if tls == nil {
			return Node{}, errors.New("pcs requires security=tls")
		}
		if pins, err = parsePins(pcs); err != nil {
			return Node{}, err
		}
	}
	if name == "" {
		name = host
	}
	return Node{Name: name, Options: options, CertSHA256: pins}, nil
}

func vlessTLS(query url.Values) (map[string]any, error) {
	security := strings.ToLower(query.Get("security"))
	switch security {
	case "", "none":
		return nil, nil
	case "tls", "reality":
	default:
		return nil, fmt.Errorf("unsupported security %q", security)
	}
	tls := map[string]any{"enabled": true}
	serverName := query.Get("sni")
	if serverName == "" {
		serverName = query.Get("peer")
	}
	setString(tls, "server_name", serverName)
	if alpn := query.Get("alpn"); alpn != "" {
		tls["alpn"] = splitList(alpn)
	}
	if isTrue(query.Get("allowInsecure")) || isTrue(query.Get("insecure")) {
		tls["insecure"] = true
	}
	fingerprint := strings.ToLower(query.Get("fp")) // Xray accepts any case
	if security == "reality" {
		publicKey := query.Get("pbk")
		if publicKey == "" {
			return nil, errors.New("reality requires pbk")
		}
		reality := map[string]any{"enabled": true, "public_key": publicKey}
		setString(reality, "short_id", query.Get("sid"))
		tls["reality"] = reality
		if fingerprint == "" {
			fingerprint = "chrome" // REALITY needs uTLS
		}
	}
	if fingerprint != "" && fingerprint != "none" {
		// "random" (a random browser preset) and "randomized" (a synthetic
		// hello) exist in the core as in Xray; HelloRandomizedNoALPN does not,
		// randomized is the closest.
		if fingerprint == "randomizednoalpn" {
			fingerprint = "randomized"
		}
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
	}
	return tls, nil
}

func vlessTransport(query url.Values) (map[string]any, error) {
	network := strings.ToLower(query.Get("type"))
	switch network {
	case "", "tcp", "raw":
		if headerType := query.Get("headerType"); headerType != "" && headerType != "none" {
			return nil, fmt.Errorf("tcp headerType %q is not supported", headerType)
		}
		return nil, nil
	case "ws", "websocket":
		transport := map[string]any{"type": "ws"}
		path := query.Get("path")
		// Xray carries early data as "?ed=N" in the path.
		if p, ed, ok := cutEarlyData(path); ok {
			path = p
			transport["max_early_data"] = ed
			transport["early_data_header_name"] = "Sec-WebSocket-Protocol"
		}
		setString(transport, "path", path)
		if hostHeader := query.Get("host"); hostHeader != "" {
			transport["headers"] = map[string]any{"Host": hostHeader}
		}
		return transport, nil
	case "httpupgrade":
		transport := map[string]any{"type": "httpupgrade"}
		setString(transport, "path", query.Get("path"))
		setString(transport, "host", query.Get("host"))
		return transport, nil
	case "grpc":
		transport := map[string]any{"type": "grpc"}
		setString(transport, "service_name", query.Get("serviceName"))
		return transport, nil
	case "http", "h2":
		transport := map[string]any{"type": "http"}
		setString(transport, "path", query.Get("path"))
		if hostHeader := query.Get("host"); hostHeader != "" {
			transport["host"] = splitList(hostHeader)
		}
		return transport, nil
	case "xhttp", "splithttp":
		transport := map[string]any{"type": "xhttp"}
		if extra := query.Get("extra"); extra != "" {
			if err := mergeXHTTPExtra(transport, extra); err != nil {
				return nil, fmt.Errorf("xhttp extra: %w", err)
			}
		}
		setString(transport, "path", query.Get("path"))
		setString(transport, "host", query.Get("host"))
		setString(transport, "mode", query.Get("mode"))
		return transport, nil
	default:
		return nil, fmt.Errorf("unsupported transport %q", network)
	}
}

func cutEarlyData(path string) (string, int, bool) {
	base, rawQuery, ok := strings.Cut(path, "?")
	if !ok {
		return path, 0, false
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return path, 0, false
	}
	ed, err := strconv.Atoi(values.Get("ed"))
	if err != nil || ed <= 0 {
		return path, 0, false
	}
	return base, ed, true
}

// mergeXHTTPExtra converts Xray's camelCase "extra" JSON into sing-box-lx
// snake_case xhttp fields. Keys sing-box-lx has no field for are dropped.
func mergeXHTTPExtra(transport map[string]any, extra string) error {
	var raw map[string]any
	if err := json.Unmarshal([]byte(extra), &raw); err != nil {
		return err
	}
	// A separate download server changes where the traffic goes: dropping
	// it would import a node that connects, but not the way the link says.
	if download, _ := raw["downloadSettings"].(map[string]any); len(download) > 0 {
		return errors.New("xhttp extra.downloadSettings (a separate download server) is not supported by the core")
	}
	converted := convertStruct(raw, reflect.TypeFor[option.V2RayXHTTPOptions]())
	for key, value := range converted {
		transport[key] = value
	}
	return nil
}

func convertStruct(raw map[string]any, structType reflect.Type) map[string]any {
	fields := jsonFields(structType)
	result := map[string]any{}
	for key, value := range raw {
		name := camelToSnake(key)
		fieldType, ok := fields[name]
		if !ok {
			continue
		}
		if converted, ok := convertValue(value, fieldType); ok {
			result[name] = converted
		}
	}
	return result
}

func convertValue(value any, fieldType reflect.Type) (any, bool) {
	for fieldType.Kind() == reflect.Pointer {
		fieldType = fieldType.Elem()
	}
	switch fieldType.Kind() {
	case reflect.String:
		switch v := value.(type) {
		case string:
			return v, true
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64), true
		case map[string]any: // Xray range object {"from": a, "to": b}
			from, okFrom := v["from"].(float64)
			to, okTo := v["to"].(float64)
			if okFrom && okTo {
				return fmt.Sprintf("%d-%d", int64(from), int64(to)), true
			}
		}
		return nil, false
	case reflect.Bool:
		v, ok := value.(bool)
		return v, ok
	case reflect.Int, reflect.Int64, reflect.Int32, reflect.Uint, reflect.Uint32, reflect.Uint64:
		v, ok := value.(float64)
		return int64(v), ok
	case reflect.Struct:
		v, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		return convertStruct(v, fieldType), true
	default:
		// Custom types (ranges, header maps) decode themselves; pass through.
		return value, true
	}
}

func jsonFields(structType reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		fields[name] = field.Type
	}
	return fields
}

// camelToSnake converts "noGRPCHeader" to "no_grpc_header" and
// "scMaxEachPostBytes" to "sc_max_each_post_bytes".
func camelToSnake(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			prevLower := i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]))
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			prevUpper := i > 0 && unicode.IsUpper(runes[i-1])
			if i > 0 && (prevLower || (prevUpper && nextLower)) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isTrue(s string) bool {
	return s == "1" || strings.EqualFold(s, "true")
}
