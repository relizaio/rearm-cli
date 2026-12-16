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
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
)

// The image list of devops checkimages (task TPF-382, design 3.5): the entries of a CycloneDX
// document or of a text file, indexed by normalised name. scanTags and its map are not used: the
// map keeps one value per name and cuts a registry port.

const (
	checkImagesComponentContainer = "container"
	checkImagesHashAlgSha256      = "SHA-256"
	checkImagesDigestPrefix       = "sha256:"
	checkImagesPurlPrefix         = "pkg:docker/"
	checkImagesPurlRepositoryURL  = "?repository_url="
)

var checkImagesDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

var errCheckImagesNotCycloneDx = errors.New("the image list is not a CycloneDX document with a components array")

// checkImagesList is the index of the list: normalised name -> the set of its entries' digests
// (possibly empty), plus the two counts the result shows.
type checkImagesList struct {
	entries  int
	unusable int
	digests  map[string]map[string]struct{}
}

func newCheckImagesList() *checkImagesList {
	return &checkImagesList{digests: map[string]map[string]struct{}{}}
}

// isCheckImagesDigest is true for the one supported digest form: sha256: and 64 lower-case hex.
func isCheckImagesDigest(d string) bool {
	return checkImagesDigestRe.MatchString(d)
}

// addEntry counts one entry; one whose reference does not parse is unusable, and a digest of
// another form than the supported one leaves the entry with a name and no digest.
func (l *checkImagesList) addEntry(reference string, digestOverride *string) {
	l.entries++
	ref, ok := ParseImageReference(reference)
	if !ok {
		l.unusable++
		return
	}
	digest := ref.Digest
	if digestOverride != nil {
		digest = *digestOverride
	}
	set, known := l.digests[ref.Name]
	if !known {
		set = map[string]struct{}{}
		l.digests[ref.Name] = set
	}
	if isCheckImagesDigest(digest) {
		set[digest] = struct{}{}
	}
}

// listed answers whether a usable entry has the name.
func (l *checkImagesList) listed(name string) bool {
	_, ok := l.digests[name]
	return ok
}

// hasDigest answers whether an entry of the name carries exactly this digest.
func (l *checkImagesList) hasDigest(name, digest string) bool {
	_, ok := l.digests[name][digest]
	return ok
}

// sortedDigests is the name's digests, sorted.
func (l *checkImagesList) sortedDigests(name string) []string {
	out := make([]string, 0, len(l.digests[name]))
	for d := range l.digests[name] {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// checkImagesListFromCycloneDx reads every element of components that is a mapping with type
// container. Every type is tested before use.
func checkImagesListFromCycloneDx(b []byte) (*checkImagesList, error) {
	var doc interface{}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, errCheckImagesNotCycloneDx
	}
	root, ok := doc.(map[string]interface{})
	if !ok {
		return nil, errCheckImagesNotCycloneDx
	}
	components, ok := root["components"].([]interface{})
	if !ok {
		return nil, errCheckImagesNotCycloneDx
	}
	l := newCheckImagesList()
	for _, c := range components {
		comp, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		if t, _ := comp["type"].(string); t != checkImagesComponentContainer {
			continue
		}
		if purl, isText := comp["purl"].(string); isText {
			// the text replacetags builds from a purl
			text := strings.ReplaceAll(purl, checkImagesPurlPrefix, "")
			if strings.Contains(text, checkImagesPurlRepositoryURL) {
				parts := strings.Split(text, checkImagesPurlRepositoryURL)
				text = parts[1] + "/" + parts[0]
			}
			l.addEntry(text, nil)
			continue
		}
		name, _ := comp["name"].(string)
		l.addEntry(name, firstSha256Hash(comp))
	}
	return l, nil
}

// firstSha256Hash is sha256: and the content of the first element of hashes whose alg is exactly
// SHA-256, or nil when there is none.
func firstSha256Hash(comp map[string]interface{}) *string {
	hashes, ok := comp["hashes"].([]interface{})
	if !ok {
		return nil
	}
	for _, h := range hashes {
		hash, ok := h.(map[string]interface{})
		if !ok {
			continue
		}
		if alg, _ := hash["alg"].(string); alg != checkImagesHashAlgSha256 {
			continue
		}
		content, _ := hash["content"].(string)
		digest := checkImagesDigestPrefix + content
		return &digest
	}
	return nil
}

// checkImagesListFromText reads every line that is not empty once spaces, tabs and carriage
// returns are trimmed at both ends.
func checkImagesListFromText(b []byte) *checkImagesList {
	l := newCheckImagesList()
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.Trim(line, " \t\r")
		if line == "" {
			continue
		}
		l.addEntry(line, nil)
	}
	return l
}
