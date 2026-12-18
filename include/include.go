// Package include expands {"$include": "path"} and {"$include_tags": "path"}
// placeholders in a profile.
//
// The placeholder is an object whose only key is "$include". Inside an array
// it is replaced by the elements of the file when the file holds an array, or
// by the file's value otherwise; as an object member value it is replaced by
// the file's value. {"$include_tags": "path"} is replaced by the "tag" values
// of the objects in the file (spliced into an array, or as an array value),
// so one rule_set file can both declare rule sets and be referenced by tag.
// A fragment may include other fragments. Relative paths
// resolve against the data directory, like rule_set and cache_file paths.
//
// Files are decoded with sing-box's own decoder, so comments and trailing
// commas are accepted exactly as in a profile.
package include

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badjson"
)

const (
	Key      = "$include"
	TagsKey  = "$include_tags"
	MaxDepth = 8
)

// Resolve returns content with every placeholder expanded. Content without
// placeholders is returned unchanged, so error positions reported by the
// core keep pointing at the user's file.
func Resolve(content []byte, baseDir string) ([]byte, error) {
	if !bytes.Contains(content, []byte(`"`+Key)) { // also matches TagsKey
		return content, nil
	}
	r := &resolver{ctx: context.Background(), baseDir: baseDir}
	value, err := decodeOne(r.ctx, content)
	if err != nil {
		return nil, err
	}
	if object, ok := value.(*badjson.JSONObject); ok {
		if d, isDirective, err := directiveOf(object); err != nil {
			return nil, err
		} else if isDirective {
			return nil, errors.New(d.key + " is not allowed as the whole profile")
		}
	}
	value, err = r.walk(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

type resolver struct {
	ctx     context.Context
	baseDir string
	stack   []string // files being expanded, for cycle detection
}

func (r *resolver) walk(value any) (any, error) {
	switch v := value.(type) {
	case *badjson.JSONObject:
		if d, ok, err := directiveOf(v); err != nil {
			return nil, err
		} else if ok {
			return r.expand(d)
		}
		for _, entry := range v.Entries() {
			expanded, err := r.walk(entry.Value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", entry.Key, err)
			}
			v.Put(entry.Key, expanded)
		}
		return v, nil
	case badjson.JSONArray:
		result := make(badjson.JSONArray, 0, len(v))
		for i, item := range v {
			if object, isObject := item.(*badjson.JSONObject); isObject {
				d, ok, err := directiveOf(object)
				if err != nil {
					return nil, fmt.Errorf("[%d]: %w", i, err)
				}
				if ok {
					loaded, err := r.expand(d)
					if err != nil {
						return nil, fmt.Errorf("[%d]: %w", i, err)
					}
					if items, isArray := loaded.(badjson.JSONArray); isArray {
						result = append(result, items...)
					} else {
						result = append(result, loaded)
					}
					continue
				}
			}
			expanded, err := r.walk(item)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			result = append(result, expanded)
		}
		return result, nil
	default:
		return value, nil
	}
}

// expand returns the value a directive stands for.
func (r *resolver) expand(d directive) (any, error) {
	loaded, err := r.load(d.path)
	if err != nil || d.key == Key {
		return loaded, err
	}
	return tagsOf(loaded, d.path)
}

// tagsOf collects the "tag" of every object of an expanded fragment.
func tagsOf(value any, path string) (badjson.JSONArray, error) {
	items, ok := value.(badjson.JSONArray)
	if !ok {
		if object, isObject := value.(*badjson.JSONObject); isObject {
			items = badjson.JSONArray{object} // a file with a single rule set
		} else {
			return nil, fmt.Errorf("%s: %s expects an array of objects with \"tag\"", path, TagsKey)
		}
	}
	tags := make(badjson.JSONArray, 0, len(items))
	for i, item := range items {
		object, isObject := item.(*badjson.JSONObject)
		if !isObject {
			return nil, fmt.Errorf("%s: [%d]: %s expects objects with \"tag\"", path, i, TagsKey)
		}
		raw, _ := object.Get("tag")
		tag, isString := raw.(string)
		if !isString || tag == "" {
			return nil, fmt.Errorf("%s: [%d]: object has no \"tag\"", path, i)
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

// load reads, decodes and expands one fragment.
func (r *resolver) load(path string) (any, error) {
	fullPath := path
	if !filepath.IsAbs(fullPath) {
		fullPath = filepath.Join(r.baseDir, fullPath)
	}
	fullPath = filepath.Clean(fullPath)
	for _, open := range r.stack {
		if strings.EqualFold(open, fullPath) { // Windows paths are case-insensitive
			return nil, fmt.Errorf("%s: include cycle", path)
		}
	}
	if len(r.stack) >= MaxDepth {
		return nil, fmt.Errorf("%s: includes nested deeper than %d", path, MaxDepth)
	}
	content, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, unwrapPathError(err))
	}
	value, err := decodeOne(r.ctx, content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	r.stack = append(r.stack, fullPath)
	defer func() { r.stack = r.stack[:len(r.stack)-1] }()
	value, err = r.walk(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}

type directive struct {
	key  string // Key or TagsKey
	path string
}

// directiveOf reports whether object is a placeholder and validates it.
func directiveOf(object *badjson.JSONObject) (directive, bool, error) {
	for _, key := range []string{Key, TagsKey} {
		raw, ok := object.Get(key)
		if !ok {
			continue
		}
		if object.Size() != 1 {
			return directive{}, false, errors.New(key + " must be the only key of its object")
		}
		path, isString := raw.(string)
		if !isString || strings.TrimSpace(path) == "" {
			return directive{}, false, errors.New(key + " must be a non-empty file path")
		}
		return directive{key: key, path: path}, true, nil
	}
	return directive{}, false, nil
}

func unwrapPathError(err error) error {
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		return pathError.Err
	}
	return err
}

// decodeOne decodes content into badjson values like badjson.Decode, with
// two differences: numbers stay json.Number, so integers beyond 2^53 are
// written back exactly, and anything after the first value is an error
// (badjson stops there, so a fragment of two objects would lose the second).
func decodeOne(ctx context.Context, content []byte) (any, error) {
	decoder := json.NewDecoderContext(ctx, bytes.NewReader(content))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if token, err := decoder.Token(); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected %v after the JSON value", token)
	}
	return value, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := new(badjson.JSONObject)
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			name, _ := key.(string)
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			object.Put(name, value)
		}
		_, err = decoder.Token() // '}'
		return object, err
	case json.Delim('['):
		array := badjson.JSONArray{}
		for decoder.More() {
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		_, err = decoder.Token() // ']'
		return array, err
	}
	return token, nil
}
