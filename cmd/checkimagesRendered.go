/*
The MIT License (MIT)
Copyright (c) 2020 - 2026 Reliza Incorporated (Reliza (tm), https://reliza.io)
Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// Reading the rendered manifests of devops checkimages (task TPF-382, design 3.4): the limited
// read, the split at separator lines, the parse of each document, and the walk over the four
// lists that name the image of a container. The input is untrusted: nothing of it is printed
// here, and a parser's error text is dropped.

const (
	checkImagesMaxInputBytes = 67108864
	checkImagesMaxDocuments  = 10000
	checkImagesSeparator     = "---"
)

var (
	errCheckImagesTooLarge     = fmt.Errorf("the rendered manifests are larger than %d bytes", checkImagesMaxInputBytes)
	errCheckImagesTooMany      = fmt.Errorf("the rendered manifests hold more than %d documents", checkImagesMaxDocuments)
	errCheckImagesNoDocument   = errors.New("the rendered manifests hold no document")
	checkImagesContainerLists  = []string{"containers", "initContainers", "ephemeralContainers"}
	checkImagesPatternChars    = "*?!|&<>"
	checkImagesPlaceholderChar = "{}$"
)

const (
	checkImagesKeyVolumes    = "volumes"
	checkImagesKeyImage      = "image"
	checkImagesKeyReference  = "reference"
	checkImagesKeyName       = "name"
	checkImagesKeyAPIVersion = "apiVersion"
	checkImagesKeyKind       = "kind"
	checkImagesKeyMetadata   = "metadata"
	checkImagesKeyNamespace  = "namespace"
)

// checkImagesWorkload is one pair of the closed table of built-in workloads (design 3.4, D20):
// an API group (the empty group for apiVersion v1) and a kind, both compared exactly.
type checkImagesWorkload struct {
	group string
	kind  string
}

var checkImagesBuiltInWorkloads = map[checkImagesWorkload]struct{}{
	{"", "Pod"}:                   {},
	{"", "PodTemplate"}:           {},
	{"", "ReplicationController"}: {},
	{"apps", "Deployment"}:        {},
	{"apps", "StatefulSet"}:       {},
	{"apps", "DaemonSet"}:         {},
	{"apps", "ReplicaSet"}:        {},
	{"batch", "Job"}:              {},
	{"batch", "CronJob"}:          {},
}

// readCheckImagesInput reads the whole input, at most 64 MiB; "-" is standard input.
func readCheckImagesInput(rendered string, stdin io.Reader) ([]byte, error) {
	var r io.Reader = stdin
	if rendered != "-" {
		f, err := os.Open(rendered)
		if err != nil {
			return nil, fmt.Errorf("cannot read the rendered manifests: %v", err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, checkImagesMaxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read the rendered manifests: %v", err)
	}
	if len(data) > checkImagesMaxInputBytes {
		return nil, errCheckImagesTooLarge
	}
	return data, nil
}

// checkImagesChunk is the text between two separator lines; afterBadSeparator marks the text
// that follows a separator line that is not bare.
type checkImagesChunk struct {
	text              []byte
	afterBadSeparator bool
}

// splitCheckImagesInput cuts the text at lines that begin with ---.
func splitCheckImagesInput(data []byte) []checkImagesChunk {
	var chunks []checkImagesChunk
	start, bad := 0, false
	for pos := 0; pos < len(data); {
		end := len(data)
		next := len(data)
		if nl := bytes.IndexByte(data[pos:], '\n'); nl >= 0 {
			end, next = pos+nl, pos+nl+1
		}
		line := data[pos:end]
		if bytes.HasPrefix(line, []byte(checkImagesSeparator)) {
			chunks = append(chunks, checkImagesChunk{data[start:pos], bad})
			bad = !isBareSeparatorRest(line[len(checkImagesSeparator):])
			start = next
		}
		pos = next
	}
	return append(chunks, checkImagesChunk{data[start:], bad})
}

// isBareSeparatorRest: only spaces, tabs and a carriage return, optionally followed by a #
// comment that a space or a tab precedes.
func isBareSeparatorRest(rest []byte) bool {
	hash := bytes.IndexByte(rest, '#')
	before := rest
	if hash >= 0 {
		if hash == 0 || (rest[hash-1] != ' ' && rest[hash-1] != '\t') {
			return false
		}
		before = rest[:hash]
	}
	return len(bytes.Trim(before, " \t\r")) == 0
}

// isBlankOrCommentsOnly: every line is empty or a comment once blanks are trimmed, which the YAML
// reader answers with null; such a chunk is skipped without being parsed.
func isBlankOrCommentsOnly(text []byte) bool {
	for _, line := range bytes.Split(text, []byte("\n")) {
		line = bytes.TrimLeft(line, " \t\r")
		if len(line) > 0 && line[0] != '#' {
			return false
		}
	}
	return true
}

// checkImagesDocument is one counted document: its number and, when it was read, its mapping.
type checkImagesDocument struct {
	number     int
	root       map[string]interface{}
	unreadable bool
}

// parseCheckImagesInput splits and parses the input. A document whose result is null is not
// counted; one after a separator that is not bare, one that does not parse and one whose root is
// not a mapping is counted and unreadable.
func parseCheckImagesInput(data []byte) ([]checkImagesDocument, error) {
	var docs []checkImagesDocument
	for _, chunk := range splitCheckImagesInput(data) {
		var doc checkImagesDocument
		switch {
		case chunk.afterBadSeparator:
			doc.unreadable = true
		case isBlankOrCommentsOnly(chunk.text):
			continue
		default:
			value, ok := parseCheckImagesChunk(chunk.text)
			if ok && value == nil {
				continue
			}
			root, isMap := value.(map[string]interface{})
			doc.root, doc.unreadable = root, !ok || !isMap
		}
		if len(docs) == checkImagesMaxDocuments {
			return nil, errCheckImagesTooMany
		}
		doc.number = len(docs) + 1
		docs = append(docs, doc)
	}
	if len(docs) == 0 {
		return nil, errCheckImagesNoDocument
	}
	return docs, nil
}

// parseCheckImagesChunk reads one document the way the Kubernetes client does; ok is false when
// it does not parse. The parser's error text is dropped: it can quote the manifest.
func parseCheckImagesChunk(text []byte) (interface{}, bool) {
	j, err := yaml.YAMLToJSON(text)
	if err != nil {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	dec.UseNumber()
	var value interface{}
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

// checkImagesObject is the nearest mapping above a field with apiVersion and kind.
type checkImagesObject struct {
	apiVersion, kind, name, namespace string
}

// isBuiltInWorkload: the object's API group and kind are one pair of the closed table.
func (o *checkImagesObject) isBuiltInWorkload() bool {
	if o == nil {
		return false
	}
	group := ""
	if slash := strings.Index(o.apiVersion, "/"); slash >= 0 {
		group = o.apiVersion[:slash]
	}
	_, ok := checkImagesBuiltInWorkloads[checkImagesWorkload{group, o.kind}]
	return ok
}

// isPatternText: one of the seven pattern characters and none of the three placeholder ones.
func isPatternText(s string) bool {
	return strings.ContainsAny(s, checkImagesPatternChars) && !strings.ContainsAny(s, checkImagesPlaceholderChar)
}

// checkImagesField is one image field read and judged.
type checkImagesField struct {
	image     string
	object    *checkImagesObject
	path      string
	container string
}

// checkImagesWalk collects what the walk of one document finds.
type checkImagesWalk struct {
	fields                 []checkImagesField
	containersWithoutImage int
	patternsNotChecked     int
}

func joinCheckImagesPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func indexCheckImagesPath(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}

// walk visits the whole value: the object first, then the three container lists and the volumes
// in a fixed order, then every value with the keys in ascending byte order.
func (w *checkImagesWalk) walk(value interface{}, path string, object *checkImagesObject) {
	switch v := value.(type) {
	case map[string]interface{}:
		if o, ok := checkImagesObjectOf(v); ok {
			object = o
		}
		for _, list := range checkImagesContainerLists {
			entries, ok := v[list].([]interface{})
			if !ok {
				continue
			}
			for i, e := range entries {
				entry, ok := e.(map[string]interface{})
				if !ok {
					continue
				}
				name, _ := entry[checkImagesKeyName].(string)
				w.readField(entry, checkImagesKeyImage, object, indexCheckImagesPath(joinCheckImagesPath(path, list), i), name)
			}
		}
		if volumes, ok := v[checkImagesKeyVolumes].([]interface{}); ok {
			for i, e := range volumes {
				volume, ok := e.(map[string]interface{})
				if !ok {
					continue
				}
				image, ok := volume[checkImagesKeyImage].(map[string]interface{})
				if !ok {
					continue
				}
				name, _ := volume[checkImagesKeyName].(string)
				p := joinCheckImagesPath(indexCheckImagesPath(joinCheckImagesPath(path, checkImagesKeyVolumes), i), checkImagesKeyImage)
				w.readField(image, checkImagesKeyReference, object, p, name)
			}
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			w.walk(v[k], joinCheckImagesPath(path, k), object)
		}
	case []interface{}:
		for i, e := range v {
			w.walk(e, indexCheckImagesPath(path, i), object)
		}
	}
}

// readField takes the first of the four cases of design 3.4 that applies.
func (w *checkImagesWalk) readField(m map[string]interface{}, key string, object *checkImagesObject, path, container string) {
	value, present := m[key]
	if !present {
		w.containersWithoutImage++
		return
	}
	text, isText := value.(string)
	if isText && isPatternText(text) && !object.isBuiltInWorkload() {
		w.patternsNotChecked++
		return
	}
	// a field that is not a text is an image with the empty text, a BAD_REFERENCE
	w.fields = append(w.fields, checkImagesField{image: text, object: object, path: path, container: container})
}

// checkImagesObjectOf: a mapping with texts under apiVersion and kind is an object.
func checkImagesObjectOf(m map[string]interface{}) (*checkImagesObject, bool) {
	apiVersion, ok := m[checkImagesKeyAPIVersion].(string)
	if !ok {
		return nil, false
	}
	kind, ok := m[checkImagesKeyKind].(string)
	if !ok {
		return nil, false
	}
	o := &checkImagesObject{apiVersion: apiVersion, kind: kind}
	if metadata, ok := m[checkImagesKeyMetadata].(map[string]interface{}); ok {
		o.name, _ = metadata[checkImagesKeyName].(string)
		o.namespace, _ = metadata[checkImagesKeyNamespace].(string)
	}
	return o, true
}
