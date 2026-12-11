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
	"regexp"
	"strings"
)

// The strict image reference parser of devops checkimages (task TPF-382, design 3.6). It is used
// for the rendered images and for the entries of the list alike, and it is deliberately not
// GetSubstitutionFromDigestedString: that one is lenient (a port can be lost, a name is matched
// by text), which is right for substitution and wrong for a verdict.

const (
	imageReferenceMaxBytes       = 512
	imageReferenceDockerHub      = "docker.io"
	imageReferenceDockerHubIndex = "index.docker.io"
	imageReferenceLocalhost      = "localhost"
	imageReferenceLibrary        = "library/"
)

var (
	imageReferenceRegistryRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	imageReferencePathPartRe = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*$`)
	imageReferenceTagRe      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// ImageReference is a parsed image reference. Name is normalised (registry and path: a lower-case
// registry, docker.io for none or index.docker.io, library/ for a one-part path on docker.io);
// Tag and Digest are as written.
type ImageReference struct{ Name, Tag, Digest string }

// ParseImageReference parses s strictly; ok is false when s is not a reference.
func ParseImageReference(s string) (ref ImageReference, ok bool) {
	// rule 1: 1 to 512 bytes, each one of A-Z a-z 0-9 . _ - / : @ (nothing is trimmed)
	if len(s) < 1 || len(s) > imageReferenceMaxBytes {
		return ImageReference{}, false
	}
	for i := 0; i < len(s); i++ {
		if !isImageReferenceByte(s[i]) {
			return ImageReference{}, false
		}
	}
	// rule 2: at most one @; digest text and the rest both non-empty
	rest := s
	digest := ""
	switch strings.Count(s, "@") {
	case 0:
	case 1:
		at := strings.Index(s, "@")
		rest, digest = s[:at], s[at+1:]
		if rest == "" || digest == "" {
			return ImageReference{}, false
		}
	default:
		return ImageReference{}, false
	}
	// rule 3: the text after the last / may hold one :, followed by the tag
	nameText := rest
	tag := ""
	lastPart := rest[strings.LastIndex(rest, "/")+1:]
	switch strings.Count(lastPart, ":") {
	case 0:
	case 1:
		colon := len(rest) - len(lastPart) + strings.Index(lastPart, ":")
		nameText, tag = rest[:colon], rest[colon+1:]
		if !imageReferenceTagRe.MatchString(tag) {
			return ImageReference{}, false
		}
	default:
		return ImageReference{}, false
	}
	// rule 4: a registry is the first part when it holds . or : or is localhost
	registry := imageReferenceDockerHub
	path := nameText
	if slash := strings.Index(nameText, "/"); slash >= 0 {
		first := nameText[:slash]
		if strings.ContainsAny(first, ".:") || first == imageReferenceLocalhost {
			registry, path = first, nameText[slash+1:]
		}
	}
	// rule 5: the registry, lower-cased, index.docker.io folded to docker.io
	registry = strings.ToLower(registry)
	if registry == imageReferenceDockerHubIndex {
		registry = imageReferenceDockerHub
	}
	if !imageReferenceRegistryRe.MatchString(registry) {
		return ImageReference{}, false
	}
	// rule 6: the path, exact and lower case only
	for _, part := range strings.Split(path, "/") {
		if !imageReferencePathPartRe.MatchString(part) {
			return ImageReference{}, false
		}
	}
	// rule 7: a one-part path on docker.io is an official image
	if registry == imageReferenceDockerHub && !strings.Contains(path, "/") {
		path = imageReferenceLibrary + path
	}
	// rule 8
	return ImageReference{Name: registry + "/" + path, Tag: tag, Digest: digest}, true
}

func isImageReferenceByte(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case c == '.', c == '_', c == '-', c == '/', c == ':', c == '@':
		return true
	}
	return false
}
