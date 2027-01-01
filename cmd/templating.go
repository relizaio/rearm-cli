package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"io"

	rearm "github.com/relizaio/rearm-client-go"
)

/*
sort map by length of keys to always prefer longer matches
*/
func sortSubstitutionMap(substitutionMap *map[string]Substitution) *[]KeyValueSorted {
	var sortedSubstitutions []KeyValueSorted
	for k, v := range *substitutionMap {
		kvs := KeyValueSorted{Key: k, Value: v, Length: len(k)}
		sortedSubstitutions = append(sortedSubstitutions, kvs)
	}
	sort.Slice(sortedSubstitutions, func(i, j int) bool {
		return sortedSubstitutions[i].Length > sortedSubstitutions[j].Length
	})
	return &sortedSubstitutions
}

func GetMatchingKeyFromSubstitution(subst Substitution) string {
	matchingKeyImage := subst.Registry + "/" + subst.Image
	return matchingKeyImage
}

func GetDigestedImageFromSubstitution(subst Substitution) string {
	digestedImage := subst.Registry + "/" + subst.Image
	if len(subst.Tag) > 0 {
		digestedImage += ":" + subst.Tag
	}
	if len(subst.Digest) > 0 {
		digestedImage += "@" + subst.Digest
	}
	return digestedImage
}

/*
This function takes as input a inFile file pointer, substitutionMap and parseMode string.
The contents of the inFile will be read and parsed according to the mappings of substitutionMap.
The output of the function is a slice of strings each representing a line to be written to
the CLI output (either outfile or stdout). If the inFile cannot be parsed for any reason
(ex: strict mode), then an error message will be displayed and a value of nil will be returned.

There are three modes for parsing input files: simple, extended and strict (default = "extended")
"simple"   mode: only replaces 'image' keys (suitable for k8s templates or compose files)
"extended" mode: replaces all keys present in substitution map (needed for helm values files)
"strict"   mode: if artifact is not found upstream, parsing fails, return nil array of lines

resolvedSp - result of resolving secrets and properties on the instance, if applicable
forDiff - boolean flag - if true, timestamps will be used instead of secrets
*/
func substituteCopyBasedOnMap(inFileOpened *os.File, substitutionMap *map[string]Substitution, parseMode string, resolvedSp SecretPropsRHResp) []string {
	resolvedProperties := map[string]string{}
	resolvedSecrets := map[string]ResolvedSecret{}

	for _, rpr := range resolvedSp.Responsewrapper.Properties {
		resolvedProperties[rpr.Key] = rpr.Value
	}

	for _, rsr := range resolvedSp.Responsewrapper.Secrets {
		resolvedSecrets[rsr.Key] = rsr
	}

	parseMode = strings.ToLower(parseMode)
	if parseMode != "simple" && parseMode != "extended" && parseMode != "strict" {
		fmt.Println("Error: '" + parseMode + "' is not a valid parsemode. Must be either 'simple' or 'extended'")
		os.Exit(1)
	}

	sortedSubstitutions := *(sortSubstitutionMap(substitutionMap))
	parsedLines := *(parseLines(inFileOpened, &sortedSubstitutions, &resolvedProperties, &resolvedSecrets))
	if parsedLines == nil {
		fmt.Println("Error: Failed to parse empty/non-existent input file: " + inFileOpened.Name())
	}
	return parsedLines
}

func parseLines(inFileOpened *os.File, sortedSubstitutions *[]KeyValueSorted, resolvedProperties *map[string]string,
	resolvedSecrets *map[string]ResolvedSecret) *[]string {
	var parsedLines []string

	inScanner := bufio.NewScanner(inFileOpened)
	establishedWhiteSpacePrefix := 0

	var bitnamiLineCache []string
	var openBlocks []strictImageBlock
	lineindex := 0
	for inScanner.Scan() {
		line := inScanner.Text()
		if isStrictParse() {
			strictObserveLine(&openBlocks, line, sortedSubstitutions, inFileOpened.Name())
		}
		isBitnamiImageStart, whiteSpacePrefix := isBitnamiImageStart(line)
		if (lineindex == 0 && strings.HasPrefix(line, "# Tags replaced with Reliza CLI")) || (lineindex == 1 && strings.HasPrefix(line, "# According to")) {
			// do nothing
		} else if isBitnamiImageStart {
			establishedWhiteSpacePrefix = whiteSpacePrefix + 2
			bitnamiLineCache = append(bitnamiLineCache, line)
		} else if len(bitnamiLineCache) > 0 && IsInBitnamiParse(line, establishedWhiteSpacePrefix) {
			bitnamiLineCache = append(bitnamiLineCache, line)
		} else if len(bitnamiLineCache) > 0 {
			parsedBitnamiLines := parseBitnamiLines(&bitnamiLineCache, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileOpened.Name())
			parsedLines = append(parsedLines, *parsedBitnamiLines...)
			bitnamiLineCache = []string{}
			line = parseLineOnScan(line, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileOpened.Name())
			parsedLines = append(parsedLines, line)
		} else {
			line = parseLineOnScan(line, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileOpened.Name())
			parsedLines = append(parsedLines, line)
		}
		lineindex++
	}
	if isStrictParse() {
		if err := inScanner.Err(); err != nil {
			failStrictRead(inFileOpened.Name(), err)
		}
	}
	if len(bitnamiLineCache) > 0 {
		parsedBitnamiLines := parseBitnamiLines(&bitnamiLineCache, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileOpened.Name())
		parsedLines = append(parsedLines, *parsedBitnamiLines...)
		bitnamiLineCache = []string{}
	}
	if isStrictParse() {
		strictCloseBlocks(&openBlocks, sortedSubstitutions, inFileOpened.Name())
	}
	return &parsedLines
}

func parseBitnamiLines(bitnamiLineCache *[]string, sortedSubstitutions *[]KeyValueSorted,
	resolvedProperties *map[string]string, resolvedSecrets *map[string]ResolvedSecret, inFileName string) *[]string {
	parsedLines, isBitnami := validateAndParseBitnamiLines(bitnamiLineCache, sortedSubstitutions)
	if !isBitnami {
		if plan, claimed := registrylessImageBlock(*bitnamiLineCache, sortedSubstitutions); claimed {
			return writeRegistrylessImageBlock(*bitnamiLineCache, plan, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileName)
		}
		if parsedLines == nil && isStrictParse() && isImageBlockHeader((*bitnamiLineCache)[0]) {
			// strict: a block shaped as a split image that the list has no digest for
			failStrictParse(inFileName, firstRepositoryLine(*bitnamiLineCache))
		}
		parsedLines = []string{}
		for _, blc := range *bitnamiLineCache {
			line := parseLineOnScan(blc, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileName)
			parsedLines = append(parsedLines, line)
		}
	}
	return &parsedLines
}

/*
*
Sample non-merged:

	image:
	  registry: docker.io
	  repository: taleodor/mafia-express
	  tag: latest
	  digest: ""

Sample merged:

	image:
	  debug: false
	  digest: ""
	  pullPolicy: IfNotPresent
	  pullSecrets: []
	  registry: docker.io
	  repository: library/redis
	  tag: latest
*/
func validateAndParseBitnamiLines(bitnamiLineCache *[]string, sortedSubstitutions *[]KeyValueSorted) ([]string, bool) {
	var parsedLines []string
	var bitnamiSubst Substitution

	bitnamiCheckMap := map[string]bool{}
	isBitnami := true
	isTagAsDigest := true

	// First pass: check for presence of required fields
	hasDigestLine := false
	hasShaLine := false
	hasRegistryLine := false
	hasRepositoryLine := false
	for _, line := range *bitnamiLineCache {
		trimmedLine := strings.Trim(line, " ")
		if strings.HasPrefix(trimmedLine, "digest: ") {
			hasDigestLine = true
		} else if strings.HasPrefix(trimmedLine, "sha: ") {
			hasShaLine = true
		} else if strings.HasPrefix(trimmedLine, "registry: ") {
			hasRegistryLine = true
		} else if strings.HasPrefix(trimmedLine, "repository: ") {
			hasRepositoryLine = true
		}
	}

	// If digest or sha line exists, this is full Bitnami format, not tag-as-digest
	if hasDigestLine || hasShaLine {
		isTagAsDigest = false
	}

	// Bitnami format requires registry, repository, tag, and digest lines
	if !hasRegistryLine || !hasRepositoryLine {
		isBitnami = false
	}

	if isBitnami || isTagAsDigest {
		for _, line := range *bitnamiLineCache {
			trimmedLine := strings.Trim(line, " ")
			if strings.HasPrefix(trimmedLine, "registry: ") {
				bitnamiCheckMap["registry"] = true
				bitnamiSubst.Registry = strings.ReplaceAll(trimmedLine, "registry: ", "")
			} else if strings.HasPrefix(trimmedLine, "repository: ") {
				bitnamiCheckMap["repository"] = true
				bitnamiSubst.Image = strings.ReplaceAll(trimmedLine, "repository: ", "")
			} else if strings.HasPrefix(trimmedLine, "tag: ") {
				bitnamiCheckMap["tag"] = true
				bitnamiSubst.Tag = strings.ReplaceAll(trimmedLine, "tag: ", "")
			} else if strings.HasPrefix(trimmedLine, "digest: ") {
				bitnamiCheckMap["digest"] = true
				bitnamiSubst.Digest = strings.ReplaceAll(trimmedLine, "digest: ", "")
			} else if strings.HasPrefix(trimmedLine, "sha: ") {
				bitnamiCheckMap["sha"] = true
				bitnamiSubst.Digest = strings.ReplaceAll(trimmedLine, "sha: ", "")
			}
		}
	}

	if isBitnami && len(bitnamiCheckMap) < 4 {
		isBitnami = false
	}

	if isTagAsDigest && len(bitnamiCheckMap) < 3 {
		isTagAsDigest = false
	}

	if isBitnami || isTagAsDigest {
		matchKey := GetMatchingKeyFromSubstitution(bitnamiSubst)
		var replacedSubst Substitution
		for _, kvs := range *sortedSubstitutions {
			k := kvs.Key
			if isImageMatchingSubstitutionKey(matchKey, k) {
				replacedSubst = kvs.Value
				break
			}
		}

		if len(replacedSubst.Digest) == 0 {
			// The block has the shape of a split image, but the tag source has
			// nothing for this image. Hand it back unclaimed so the caller
			// parses it line by line like any other block -- returning an empty
			// slice while still reporting a match silently deleted the whole
			// block from the output.
			return nil, false
		}

		if len(replacedSubst.Digest) > 0 {
			for _, line := range *bitnamiLineCache {
				trimmedLine := strings.Trim(line, " ")
				if strings.HasPrefix(trimmedLine, "registry: ") {
					colonIndex := strings.Index(line, ":")
					prefix := line[:colonIndex+1]
					parsedLines = append(parsedLines, prefix+" "+replacedSubst.Registry)
				} else if strings.HasPrefix(trimmedLine, "repository: ") {
					colonIndex := strings.Index(line, ":")
					prefix := line[:colonIndex+1]
					parsedLines = append(parsedLines, prefix+" "+replacedSubst.Image)
				} else if strings.HasPrefix(trimmedLine, "tag: ") {
					colonIndex := strings.Index(line, ":")
					prefix := line[:colonIndex+1]
					if isBitnami {
						// Full Bitnami format with separate digest/sha field - tag only
						parsedLines = append(parsedLines, prefix+" "+replacedSubst.Tag)
					} else if isTagAsDigest {
						// No separate digest/sha field - combine tag@digest.
						// With no tag to combine, write the bare digest: charts
						// that take a digest through the tag field accept
						// "sha256:..." on its own, whereas "@sha256:..." is not
						// a valid reference.
						if len(replacedSubst.Tag) > 0 {
							parsedLines = append(parsedLines, prefix+" "+replacedSubst.Tag+"@"+replacedSubst.Digest)
						} else {
							parsedLines = append(parsedLines, prefix+" "+replacedSubst.Digest)
						}
					}
				} else if strings.HasPrefix(trimmedLine, "digest: ") {
					colonIndex := strings.Index(line, ":")
					prefix := line[:colonIndex+1]
					parsedLines = append(parsedLines, prefix+" "+replacedSubst.Digest)
				} else if strings.HasPrefix(trimmedLine, "sha: ") {
					colonIndex := strings.Index(line, ":")
					prefix := line[:colonIndex+1]
					// For sha field, strip the "sha256:" prefix
					shaValue := strings.TrimPrefix(replacedSubst.Digest, "sha256:")
					parsedLines = append(parsedLines, prefix+" "+shaValue)
				} else {
					parsedLines = append(parsedLines, line)
				}
			}
		}
	}

	if !isBitnami && !isTagAsDigest {
		parsedLines = *bitnamiLineCache
	}

	return parsedLines, isBitnami || isTagAsDigest
}

func isImageMatchingSubstitutionKey(image string, substKey string) bool {
	imageMatch := strings.Replace(image, "docker.io/library/", "", 1)
	imageMatch = strings.Replace(imageMatch, "docker.io/", "", 1)
	substKeyMatch := strings.Replace(substKey, "docker.io/library/", "", 1)
	substKeyMatch = strings.Replace(substKeyMatch, "docker.io/", "", 1)
	return (imageMatch == substKeyMatch)
}

/*
The registry-less image block, the layout helm create writes: a bare image: header over a block with one
repository: line, one tag: line, at most one digest: or sha: line and no registry: line. The block is
claimed when its repository value and the usable entries of the list are one image name by
ParseImageReference and those entries give one tag and digest. The repository: line is then kept as the
chart wrote it and the tag: line gets "tag@digest"; with a digest: or sha: line, the tag and the digest
go to their own lines. Every value written is in double quotes, and only after repository, a colon and
the new tag text (and the digest) parse to the block's name and the entry's digest. Any other block is
not claimed and is handled as before, in every parse mode.
*/

// registrylessLineKind is what the registry-less block form does with one line of a claimed block
type registrylessLineKind int

const (
	registrylessLineCopied  registrylessLineKind = iota // the line as it is
	registrylessLineWritten                             // the text of the plan
	registrylessLineOther                               // the line path, as for a line outside a block
)

// registrylessLine is the plan for one line of a claimed block
type registrylessLine struct {
	kind registrylessLineKind
	text string
}

// the keys the registry-less block form reads
const (
	registrylessKeyImage      = "image"
	registrylessKeyRegistry   = "registry"
	registrylessKeyRepository = "repository"
	registrylessKeyTag        = "tag"
	registrylessKeyDigest     = "digest"
	registrylessKeySha        = "sha"
)

const (
	registrylessDoubleQuote    = `"`
	registrylessSingleQuote    = `'`
	registrylessBackslash      = `\`
	registrylessComment        = "#"
	registrylessBlank          = " "
	registrylessIndentation    = " \t"
	registrylessTab            = "\t"
	registrylessDigestPrefix   = "sha256:"
	registrylessTagMaxBytes    = 256
	registrylessDigestMaxBytes = 128
)

// registrylessNullValues are the plain values that read as empty
var registrylessNullValues = map[string]bool{"null": true, "Null": true, "NULL": true, "~": true}

// registrylessBlockKeys are the keys whose lines the form reads; a line of any other key takes the line path
var registrylessBlockKeys = []string{registrylessKeyRegistry, registrylessKeyRepository, registrylessKeyTag, registrylessKeyDigest, registrylessKeySha}

var (
	registrylessTagValueRe     = regexp.MustCompile(`^[A-Za-z0-9_.:@-]+$`)
	registrylessDigestValueRe  = regexp.MustCompile(`^[A-Za-z0-9:]+$`)
	registrylessUsableDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// registrylessValue is the readable value of a key line: the value without its quotes, and its comment
type registrylessValue struct {
	value   string // empty for every empty form
	comment string // from the # on; empty when the line has no comment
}

// registrylessKeyLine is a key line of the block the form reads
type registrylessKeyLine struct {
	index  int    // the line's place in the block
	prefix string // the line up to and including the key's colon
	value  registrylessValue
}

/*
registrylessImageBlock decides whether the form claims a gathered block and returns, when it does, the
plan for each of its lines (the header first)
*/
func registrylessImageBlock(lines []string, sortedSubstitutions *[]KeyValueSorted) ([]registrylessLine, bool) {
	if len(lines) == 0 || !isImageBlockHeader(lines[0]) {
		return nil, false
	}
	keyLines := map[string]registrylessKeyLine{}
	for i := 1; i < len(lines); i++ {
		text := strings.TrimLeft(lines[i], registrylessIndentation)
		if strings.HasPrefix(text, registrylessKeyImage+":") {
			return nil, false
		}
		key, isKeyLine := registrylessLineKey(text)
		if !isKeyLine {
			continue
		}
		if key == registrylessKeyRegistry || strings.Contains(lines[i], registrylessTab) {
			return nil, false
		}
		if _, seen := keyLines[key]; seen {
			return nil, false
		}
		value, readable := readRegistrylessValue(text[len(key)+1:])
		if !readable || !isRegistrylessValueAccepted(key, value.value) {
			return nil, false
		}
		indent := len(lines[i]) - len(text)
		keyLines[key] = registrylessKeyLine{index: i, prefix: lines[i][:indent+len(key)+1], value: value}
	}
	repository, hasRepository := keyLines[registrylessKeyRepository]
	tag, hasTag := keyLines[registrylessKeyTag]
	digest, hasDigest := keyLines[registrylessKeyDigest]
	sha, hasSha := keyLines[registrylessKeySha]
	if !hasRepository || !hasTag || (hasDigest && hasSha) {
		return nil, false
	}
	blockRef, _ := ParseImageReference(repository.value.value)
	answerTag, answerDigest, answered := registrylessAnswer(blockRef.Name, sortedSubstitutions)
	if !answered {
		return nil, false
	}

	plan := make([]registrylessLine, len(lines))
	plan[0] = registrylessLine{kind: registrylessLineCopied}
	for i := 1; i < len(lines); i++ {
		plan[i] = registrylessLine{kind: registrylessLineOther}
	}
	plan[repository.index] = registrylessLine{kind: registrylessLineCopied}

	newTag := answerTag
	var join string
	if !hasDigest && !hasSha {
		if newTag == "" {
			newTag = registrylessChartTag(tag.value.value)
		}
		if newTag == "" {
			return nil, false
		}
		join = repository.value.value + ":" + newTag + "@" + answerDigest
		plan[tag.index] = registrylessLine{kind: registrylessLineWritten, text: registrylessWrittenLine(tag, newTag+"@"+answerDigest)}
	} else {
		if newTag == "" {
			newTag = tag.value.value
			plan[tag.index] = registrylessLine{kind: registrylessLineCopied}
		} else {
			plan[tag.index] = registrylessLine{kind: registrylessLineWritten, text: registrylessWrittenLine(tag, newTag)}
		}
		join = repository.value.value + "@" + answerDigest
		if newTag != "" {
			join = repository.value.value + ":" + newTag + "@" + answerDigest
		}
		if hasDigest {
			plan[digest.index] = registrylessLine{kind: registrylessLineWritten, text: registrylessWrittenLine(digest, answerDigest)}
		} else {
			plan[sha.index] = registrylessLine{kind: registrylessLineWritten, text: registrylessWrittenLine(sha, strings.TrimPrefix(answerDigest, registrylessDigestPrefix))}
		}
	}
	if joined, ok := ParseImageReference(join); !ok || joined.Name != blockRef.Name || joined.Digest != answerDigest {
		return nil, false
	}
	return plan, true
}

// writeRegistrylessImageBlock writes a claimed block by its plan; the other lines take the line path
func writeRegistrylessImageBlock(lines []string, plan []registrylessLine, sortedSubstitutions *[]KeyValueSorted,
	resolvedProperties *map[string]string, resolvedSecrets *map[string]ResolvedSecret, inFileName string) *[]string {
	written := make([]string, 0, len(lines))
	for i, line := range lines {
		switch plan[i].kind {
		case registrylessLineWritten:
			written = append(written, plan[i].text)
		case registrylessLineOther:
			written = append(written, parseLineOnScan(line, sortedSubstitutions, resolvedProperties, resolvedSecrets, inFileName))
		default:
			written = append(written, line)
		}
	}
	return &written
}

// registrylessLineKey is the key of a block line (its text after the indentation) when it is one the form reads
func registrylessLineKey(text string) (string, bool) {
	for _, key := range registrylessBlockKeys {
		rest, found := strings.CutPrefix(text, key+":")
		if found && (rest == "" || strings.HasPrefix(rest, registrylessBlank) || strings.HasPrefix(rest, registrylessTab)) {
			return key, true
		}
	}
	return "", false
}

/*
readRegistrylessValue reads the text after a key's colon: nothing or blanks, blanks and a comment, or one
blank or more, a value (plain up to the next blank, in double quotes without a backslash, or in single
quotes), then nothing, blanks, or blanks and a comment. A plain null spelling and an empty quoted value
are empty.
*/
func readRegistrylessValue(rest string) (registrylessValue, bool) {
	text := strings.TrimLeft(rest, registrylessBlank)
	if text == "" {
		return registrylessValue{}, true
	}
	if strings.HasPrefix(text, registrylessComment) {
		return registrylessValue{comment: text}, true
	}
	var value, after string
	switch {
	case strings.HasPrefix(text, registrylessDoubleQuote), strings.HasPrefix(text, registrylessSingleQuote):
		quote := text[:1]
		closing := strings.Index(text[1:], quote)
		if closing < 0 {
			return registrylessValue{}, false
		}
		value, after = text[1:1+closing], text[2+closing:]
		if quote == registrylessDoubleQuote && strings.Contains(value, registrylessBackslash) {
			return registrylessValue{}, false
		}
	default:
		value = text
		if blank := strings.Index(text, registrylessBlank); blank >= 0 {
			value, after = text[:blank], text[blank:]
		}
		if registrylessNullValues[value] {
			value = ""
		}
	}
	if after == "" {
		return registrylessValue{value: value}, true
	}
	if !strings.HasPrefix(after, registrylessBlank) {
		return registrylessValue{}, false
	}
	trailing := strings.TrimLeft(after, registrylessBlank)
	if trailing == "" {
		return registrylessValue{value: value}, true
	}
	if !strings.HasPrefix(trailing, registrylessComment) {
		return registrylessValue{}, false
	}
	return registrylessValue{value: value, comment: trailing}, true
}

// isRegistrylessValueAccepted is true when a key's value (quotes taken off) is one the form reads
func isRegistrylessValueAccepted(key string, value string) bool {
	switch key {
	case registrylessKeyRepository:
		ref, ok := ParseImageReference(value)
		return ok && ref.Tag == "" && ref.Digest == ""
	case registrylessKeyTag:
		return value == "" || (len(value) <= registrylessTagMaxBytes && registrylessTagValueRe.MatchString(value))
	case registrylessKeyDigest, registrylessKeySha:
		return value == "" || (len(value) <= registrylessDigestMaxBytes && registrylessDigestValueRe.MatchString(value))
	}
	return false
}

// registrylessChartTag is the chart's own tag: the tag value before its first @ when that text is a tag, else empty
func registrylessChartTag(tagValue string) string {
	chartTag, _, _ := strings.Cut(tagValue, "@")
	if !imageReferenceTagRe.MatchString(chartTag) {
		return ""
	}
	return chartTag
}

/*
registrylessAnswer is the tag and digest the list gives for an image name: the entries whose own registry
and image parse to the name, kept when usable, must all agree; otherwise there is no answer
*/
func registrylessAnswer(name string, sortedSubstitutions *[]KeyValueSorted) (string, string, bool) {
	answered := false
	var tag, digest string
	for _, kvs := range *sortedSubstitutions {
		entry, ok := ParseImageReference(kvs.Value.Registry + "/" + kvs.Value.Image)
		if !ok || entry.Tag != "" || entry.Digest != "" || entry.Name != name || !isRegistrylessEntryUsable(kvs.Value) {
			continue
		}
		if !answered {
			tag, digest, answered = kvs.Value.Tag, kvs.Value.Digest, true
		} else if kvs.Value.Tag != tag || kvs.Value.Digest != digest {
			return "", "", false
		}
	}
	return tag, digest, answered
}

// isRegistrylessEntryUsable is true when an entry's digest is sha256 in lower-case hex and its tag is empty or a tag
func isRegistrylessEntryUsable(subst Substitution) bool {
	return registrylessUsableDigestRe.MatchString(subst.Digest) && (subst.Tag == "" || imageReferenceTagRe.MatchString(subst.Tag))
}

// registrylessWrittenLine is a key line with a new value in double quotes, its comment kept
func registrylessWrittenLine(keyLine registrylessKeyLine, value string) string {
	line := keyLine.prefix + registrylessBlank + registrylessDoubleQuote + value + registrylessDoubleQuote
	if keyLine.value.comment != "" {
		line += registrylessBlank + keyLine.value.comment
	}
	return line
}

/*
*
Returns true if is start and returns number of whitespace before image
*/
func isBitnamiImageStart(line string) (bool, int) {
	isBitnamiImageStart := false
	trimmed := strings.TrimSpace(line)
	if trimmed == "image:" || strings.HasPrefix(trimmed, "image:") {
		isBitnamiImageStart = true
	}
	whiteSpacePrefix := strings.Split(line, "image:")[0]
	return isBitnamiImageStart, len(whiteSpacePrefix)
}

func IsInBitnamiParse(line string, whitespacePrefix int) bool {
	isInParse := false
	re := regexp.MustCompile(`^\s{` + strconv.Itoa(whitespacePrefix) + `}[^\s]`)
	if re.MatchString(line) {
		isInParse = true
	}
	return isInParse
}

func parseLineOnScan(line string, sortedSubstitutions *[]KeyValueSorted, resolvedProperties *map[string]string,
	resolvedSecrets *map[string]ResolvedSecret, inFileName string) string {
	// a header as read is judged by the block rule of strict parse alone (strictObserveLine)
	isHeader := isImageBlockHeader(line)
	line, matchFound := substituteLineOnScan(line, sortedSubstitutions, resolvedProperties, resolvedSecrets)
	if !isHeader {
		strictCheckLine(line, matchFound, inFileName)
	}
	return line
}

/*
substituteLineOnScan resolves properties and secrets on the line and substitutes the first matching
image of the substitution map; it returns the line and whether an image was substituted
*/
func substituteLineOnScan(line string, sortedSubstitutions *[]KeyValueSorted, resolvedProperties *map[string]string,
	resolvedSecrets *map[string]ResolvedSecret) (string, bool) {
	// resolve props and secrets first
	pspArr := parseLineToSecrets(line)
	for _, psp := range pspArr {
		if len((*resolvedProperties)[psp.Key]) < 1 && len(psp.Default) > 0 {
			(*resolvedProperties)[psp.Key] = psp.Default
		}
		// locate value corresponding to key
		if psp.Type == "PROPERTY" {
			propVal, isPropExists := (*resolvedProperties)[psp.Key]
			if !isPropExists {
				fmt.Println("Property " + psp.Key + " not set; also make sure that --resolveprops flag is set to true; exiting...")
				os.Exit(1)
			}
			line = strings.ReplaceAll(line, psp.Wholetext, propVal)
		} else if psp.Type == "SECRET" || psp.Type == "PLAINSECRET" {
			rs, isSecretExists := (*resolvedSecrets)[psp.Key]
			if !isSecretExists {
				fmt.Println("Secret " + psp.Key + " not set or not available; also make sure that --resolveprops flag is set to true; exiting...")
				os.Exit(1)
			}
			if forDiff {
				ts := fmt.Sprintf("%d", rs.Timestamp)
				line = strings.ReplaceAll(line, psp.Wholetext, ts)
			} else if psp.Type == "SECRET" {
				line = strings.ReplaceAll(line, psp.Wholetext, rs.Secret)
			} else if psp.Type == "PLAINSECRET" {
				createNamespaceIfMissing(namespace)
				plainSecret := resolvePlainSecret(rs.Secret, namespace)
				line = strings.ReplaceAll(line, psp.Wholetext, plainSecret)
			}
		}
	}

	matchFound := false // flag used for strict mode to indicate if we fail to find image match (for strict mode)

	// check if line contains any key of substitution map
	for _, kvs := range *sortedSubstitutions {

		k := kvs.Key
		v := GetDigestedImageFromSubstitution(kvs.Value)

		// have a version stripping docker.io and docker.io/library if it's present
		// for this establish base image text
		baseImageText := ""

		if strings.Contains(line, k+":") || strings.Contains(line, k+"@") || strings.HasSuffix(line, k) {
			baseImageText = k
		}

		if len(baseImageText) < 1 {
			// try stripping docker.io
			contText := strings.Replace(k, "docker.io/", "", 1)
			if strings.Contains(line, contText+":") || strings.Contains(line, contText+"@") || strings.HasSuffix(line, contText) {
				baseImageText = contText
			}
		}

		if len(baseImageText) < 1 {
			// try stripping docker.io/library
			contText := strings.Replace(k, "docker.io/library/", "", 1)
			// note that exact match is too loose here, so instead we only look for image: pattern
			if !strings.Contains(line, "//"+contText) &&
				(strings.Contains(line, contText+":") || strings.Contains(line, contText+"@") || strings.Contains(strings.ToLower(line), "image: "+contText) ||
					strings.Contains(strings.ToLower(line), "image:"+contText)) {
				baseImageText = contText
			}
		}

		if len(baseImageText) > 0 && !strings.HasSuffix(line, ":") && !strings.Contains(line, baseImageText+": ") {
			// if simple mode, only substitute if line begins with 'image:' key
			re := regexp.MustCompile(`^\s*image:`)
			// if parseMode is not simple, always substitute line, if parseMode is simple, only substitute line if it has an 'image' tag (ie: matches regex)
			if parseMode != "simple" || re.MatchString(line) {
				//split line before image name and concat with substitution map value
				parts := strings.Split(line, baseImageText)

				startLine := parts[0]
				// the substitution value names docker.io itself, so a docker.io the line already has goes first
				if kvs.Value.Registry == "docker.io" {
					startLine = dockerHubPrefixRegex.ReplaceAllString(startLine, "$1")
				}
				// remove beginning quotes if present
				re := regexp.MustCompile("\"$")
				startLine = re.ReplaceAllLiteralString(startLine, "")
				re = regexp.MustCompile("'$")
				startLine = re.ReplaceAllLiteralString(startLine, "")

				matchFound = true
				line = startLine + v
				break
			}
		}
	}

	return line, matchFound
}

// dockerHubPrefixRegex reads the Docker Hub host that ends the text before an image name, and only as
// the start of the reference: in mirror.example.com/docker.io/ it is part of the mirror's path
var dockerHubPrefixRegex = regexp.MustCompile(`(^|[^A-Za-z0-9._/-])(?:index\.)?docker\.io/(?:library/)?$`)

/*
strictCheckLine - strict mode: if line has an image tag, but no matching key found in substitution map,
exit process with error code
*/
func strictCheckLine(line string, matchFound bool, inFileName string) {
	re := regexp.MustCompile(`(?i)^\s*image:`)
	if !matchFound && isStrictParse() && re.MatchString(line) {
		failStrictParse(inFileName, line)
	}
}

// failStrictParse ends the run as strict parse ends it: the named line, trimmed, on stdout, exit 1
func failStrictParse(inFileName string, namedLine string) {
	fmt.Println("Error: Failed to parse infile '" + inFileName + "'. Parse mode is set to 'strict' and cannot find artifact in substitution map: \n\t" + strings.TrimSpace(namedLine))
	os.Exit(1)
}

// isStrictParse is true when the parse mode is strict, in any case
func isStrictParse() bool {
	return strings.EqualFold(parseMode, "strict")
}

// isImageBlockHeader is true for the key image: with no value (the header of an image block)
func isImageBlockHeader(line string) bool {
	return strings.TrimSpace(line) == "image:"
}

/*
The block rule of strict parse. Under strict parse every bare image: header is judged here and by nothing
else: over the lines as the scanner returns them (before a placeholder is resolved), without the
collector, the block parser or the line substitution. A header passes only when every line of its block
is read by the small grammar below and the block has one repository key whose value (joined with the
registry value when there is one) is a listed image, or the block holds only pull keys or no line.
Every other header ends the run. A block ends at the first content line not indented deeper than its
header; empty lines and comments neither end a block nor belong to one.
*/

var (
	strictKeyLineRegex     = regexp.MustCompile(`^([A-Za-z0-9_.-]+):(?: +(.*))?$`)
	strictEntryLineRegex   = regexp.MustCompile(`^-(?: +(.*))?$`)
	strictSimpleValueRegex = regexp.MustCompile(`^(?:[A-Za-z0-9._/:@+~-]+|"[^"\\]*"|'[^']*'|\[[^\[\]{}"'#]*\]|\{[^\[\]{}"'#]*\})(?: +#.*)?$`)
	strictNameRegex        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// strictPlaceholderText starts a property or secret placeholder, which is replaced after the verdict
const strictPlaceholderText = "$RELIZA{"

// strictPullKeys are the keys a block may hold without naming an image
var strictPullKeys = map[string]bool{
	"pullPolicy":       true,
	"imagePullPolicy":  true,
	"pullSecrets":      true,
	"imagePullSecrets": true,
	"debug":            true,
}

// strictImageBlock is an open header of the block rule
type strictImageBlock struct {
	header          string
	indent          int  // h, the header's indentation
	blockIndent     int  // c, the indentation of the first block line
	hasBlockLine    bool // c is known
	keys            map[string]bool
	repositoryLine  string
	repositoryValue string
	hasRepository   bool
	registryValue   string
	hasRegistry     bool
	lastKeyOpen     bool // the last key line has no value on its line
}

// strictObserveLine applies the block rule to one line as read (3.10 point 4, steps 1 to 5)
func strictObserveLine(openBlocks *[]strictImageBlock, line string, sortedSubstitutions *[]KeyValueSorted, inFileName string) {
	isHeader := isImageBlockHeader(line)
	if len(*openBlocks) == 0 && !isHeader {
		return
	}
	// step 1: printable ASCII only
	for i := 0; i < len(line); i++ {
		if line[i] < 0x20 || line[i] > 0x7E {
			failStrictNotRead(inFileName, line)
		}
	}
	indent := len(line) - len(strings.TrimLeft(line, " "))
	text := strings.TrimLeft(line, " ")
	// step 2: an empty line or a comment
	if len(text) == 0 || strings.HasPrefix(text, "#") {
		if strings.Contains(line, strictPlaceholderText) {
			failStrictNotRead(inFileName, line)
		}
		return
	}
	// step 3: the blocks this line ends
	for len(*openBlocks) > 0 {
		top := &(*openBlocks)[len(*openBlocks)-1]
		if indent > top.indent {
			break
		}
		if !top.hasBlockLine && indent == top.indent && strings.HasPrefix(text, "-") {
			failStrictNotRead(inFileName, line)
		}
		strictBlockVerdict(top, sortedSubstitutions, inFileName)
		*openBlocks = (*openBlocks)[:len(*openBlocks)-1]
	}
	// step 4: a block line of the top header
	if len(*openBlocks) > 0 {
		strictReadBlockLine(&(*openBlocks)[len(*openBlocks)-1], line, indent, strings.TrimSpace(line), inFileName)
	}
	// step 5: a header opens a block
	if isHeader {
		*openBlocks = append(*openBlocks, strictImageBlock{header: line, indent: indent, keys: map[string]bool{}})
	}
}

// strictReadBlockLine reads one block line in the grammar of 3.10 point 4, step 4; t is the line trimmed
func strictReadBlockLine(block *strictImageBlock, line string, indent int, t string, inFileName string) {
	if strings.Contains(line, strictPlaceholderText) {
		failStrictNotRead(inFileName, line)
	}
	if !block.hasBlockLine {
		block.blockIndent = indent
		block.hasBlockLine = true
	}
	keyMatch := strictKeyLineRegex.FindStringSubmatch(t)
	entryMatch := strictEntryLineRegex.FindStringSubmatch(t)
	switch {
	case indent < block.blockIndent:
		failStrictNotRead(inFileName, line)
	case indent == block.blockIndent && keyMatch != nil:
		key, value := keyMatch[1], strictLineValue(keyMatch[2])
		if block.keys[key] {
			failStrictNotRead(inFileName, line)
		}
		block.keys[key] = true
		if key == "repository" || key == "registry" {
			if !strictNameRegex.MatchString(value) {
				failStrictNotRead(inFileName, line)
			}
			if key == "repository" {
				block.repositoryLine, block.repositoryValue, block.hasRepository = line, value, true
			} else {
				block.registryValue, block.hasRegistry = value, true
			}
			block.lastKeyOpen = false
		} else {
			if value != "" && !strictSimpleValueRegex.MatchString(value) {
				failStrictNotRead(inFileName, line)
			}
			block.lastKeyOpen = value == ""
		}
	case (indent == block.blockIndent && entryMatch != nil) || (indent > block.blockIndent && (keyMatch != nil || entryMatch != nil)):
		value := ""
		if keyMatch != nil {
			value = strictLineValue(keyMatch[2])
		} else if entryKeyMatch := strictKeyLineRegex.FindStringSubmatch(entryMatch[1]); entryKeyMatch != nil {
			value = strictLineValue(entryKeyMatch[2])
		} else {
			value = strictLineValue(entryMatch[1])
		}
		if !block.lastKeyOpen || (value != "" && !strictSimpleValueRegex.MatchString(value)) {
			failStrictNotRead(inFileName, line)
		}
	default:
		failStrictNotRead(inFileName, line)
	}
}

// strictLineValue is the value of a key line or an entry line: empty when absent or a comment
func strictLineValue(value string) string {
	if strings.HasPrefix(value, "#") {
		return ""
	}
	return value
}

// strictBlockVerdict judges a block that has ended: it names a listed image, or none and holds only pull keys
func strictBlockVerdict(block *strictImageBlock, sortedSubstitutions *[]KeyValueSorted, inFileName string) {
	if block.hasRepository {
		image := block.repositoryValue
		if block.hasRegistry {
			image = block.registryValue + "/" + block.repositoryValue
		}
		if !isStrictImageListed(image, sortedSubstitutions) {
			failStrictParse(inFileName, block.repositoryLine)
		}
		return
	}
	for key := range block.keys {
		if !strictPullKeys[key] {
			failStrictParse(inFileName, block.header)
		}
	}
}

// strictCloseBlocks judges every block still open at the end of the file, the innermost first
func strictCloseBlocks(openBlocks *[]strictImageBlock, sortedSubstitutions *[]KeyValueSorted, inFileName string) {
	for i := len(*openBlocks) - 1; i >= 0; i-- {
		strictBlockVerdict(&(*openBlocks)[i], sortedSubstitutions, inFileName)
	}
	*openBlocks = nil
}

// strictImageName is the name without a leading docker.io/, then without a leading library/ when one part follows
func strictImageName(name string) string {
	name = strings.TrimPrefix(name, "docker.io/")
	if rest, found := strings.CutPrefix(name, "library/"); found && !strings.Contains(rest, "/") {
		name = rest
	}
	return name
}

// isStrictImageListed is true when the list has an entry whose key and whose own registry and image both equal the image
func isStrictImageListed(image string, sortedSubstitutions *[]KeyValueSorted) bool {
	want := strictImageName(image)
	for _, kvs := range *sortedSubstitutions {
		if strictImageName(kvs.Key) == want && strictImageName(GetMatchingKeyFromSubstitution(kvs.Value)) == want {
			return true
		}
	}
	return false
}

// firstRepositoryLine is the first line of a gathered block whose trimmed text starts with repository:, else its first line
func firstRepositoryLine(bitnamiLineCache []string) string {
	for _, line := range bitnamiLineCache {
		if strings.HasPrefix(strings.TrimSpace(line), "repository:") {
			return line
		}
	}
	return bitnamiLineCache[0]
}

// failStrictNotRead ends the run on a line of an image block that strict parse does not read
func failStrictNotRead(inFileName string, namedLine string) {
	fmt.Println("Error: Failed to parse infile '" + inFileName + "'. Parse mode is set to 'strict' and cannot read this line of an image block: \n\t" + strings.TrimSpace(namedLine))
	os.Exit(1)
}

// failStrictRead ends the run when the input file could not be read to its end
func failStrictRead(inFileName string, err error) {
	fmt.Println("Error: Failed to parse infile '" + inFileName + "'. Parse mode is set to 'strict' and the file could not be read to its end: " + err.Error())
	os.Exit(1)
}

/*
This function addds some extra meta data info as comments to the top of the outfile
that is created by the replacetags command. If no outfile is specified, the data
will instead be written directly the stdout.

The first line notes the version of reliza-cli that ran the command to generate the outfile, as
well as the date the file was generated.
The second line contains info about where the replaced tags were sourced from.
*/
func addProvenanceToReplaceTagsOutput(outFileOpened *os.File, apiKeyId string, tagSourceFile string, environment string, instance string, instanceURI string, revision string, stateType string, version string, product string) {
	var provenanceLine1 string
	var provenanceLine2 string

	// First line: current reliza-cli version and current datetime
	currentDateTimeFormatted := time.Now().UTC().Format(time.RFC3339)
	relizaCliCurrentVersion := Version // This is not really getting updated atm??
	provenanceLine1 = "# Tags replaced with Reliza CLI version " + relizaCliCurrentVersion + " on " + currentDateTimeFormatted

	// Second line: where tags come from, either:
	// (tagsource file) or (product+version) or (product+environment)
	// or (instance+revision/stateType) or (instanceuri+revision/stateType)
	// or (apiKeyId suffix, if using apiKeyId+apiKey pair from instance)
	if len(stateType) == 0 {
		stateType = "PLAN"
	}
	if tagSourceFile != "" {
		provenanceLine2 = "# According to tag source file " + tagSourceFile
	} else if len(product) > 0 && len(version) > 0 {
		provenanceLine2 = "# According to product " + product + " version " + version
	} else if len(product) > 0 && len(environment) > 0 {
		provenanceLine2 = "# According to the latest release of product " + product + " approved for the " + strings.ToUpper(environment) + " environment"
	} else if len(instance) > 0 {
		if len(revision) > 0 {
			provenanceLine2 = "# According to " + stateType + " state, revision " + revision + " of the instance " + instance
		} else {
			provenanceLine2 = "# According to " + stateType + " state of the instance " + instance
		}
	} else if len(instanceURI) > 0 {
		if len(revision) > 0 {
			provenanceLine2 = "# According to " + stateType + " state, revision " + revision + " of the instance at " + instanceURI
		} else {
			provenanceLine2 = "# According to " + stateType + " state of the instance at " + instanceURI
		}
	} else if strings.HasPrefix(apiKeyId, "INSTANCE__") {
		instUUIDFromAPIKeyId := apiKeyId[10:37]
		if len(revision) > 0 {
			provenanceLine2 = "# According to " + stateType + " state, revision " + revision + " of the instance " + instUUIDFromAPIKeyId
		} else {
			provenanceLine2 = "# According to " + stateType + " state of the instance " + instUUIDFromAPIKeyId
		}
	} else if strings.HasPrefix(apiKeyId, "CLUSTER__") {
		instUUIDFromAPIKeyId := apiKeyId[9:36]
		if len(revision) > 0 {
			provenanceLine2 = "# According to " + stateType + " state, revision " + revision + " of the instance " + instUUIDFromAPIKeyId
		} else {
			provenanceLine2 = "# According to " + stateType + " state of the instance " + instUUIDFromAPIKeyId
		}
	} else {
		// should have at least one of those things
		provenanceLine2 = "missing replacetags input"
	}

	// Write provenance data to outfile (or stdout if no outfile)
	if outFileOpened != nil {
		outFileOpened.WriteString(provenanceLine1 + "\n")
		outFileOpened.WriteString(provenanceLine2 + "\n")
	} else {
		// If no outfile specified, write to stdout
		fmt.Print(provenanceLine1 + "\n")
		fmt.Print(provenanceLine2 + "\n")
	}
}

func scanTagFile(tagSourceFile string, typeVal string) map[string]string {
	tagFile, fileOpenErr := os.Open(tagSourceFile)
	if fileOpenErr != nil {
		fmt.Println("Error opening tagSourceFile = " + tagSourceFile)
		fmt.Println(fileOpenErr)
		os.Exit(1)
	}

	tagSourceMap := map[string]string{}

	if typeVal == "cyclonedx" {
		cycloneBytes, ioReadErr := io.ReadAll(tagFile)
		if ioReadErr != nil {
			fmt.Println("Error opening tagFile = " + tagSourceFile)
			fmt.Println(ioReadErr)
			os.Exit(1)
		}
		var bomJSON map[string]interface{}
		json.Unmarshal(cycloneBytes, &bomJSON)
		extractComponentsFromCycloneJSON(bomJSON, tagSourceMap)

	} else if typeVal == "text" {
		tagScanner := bufio.NewScanner(tagFile)
		for tagScanner.Scan() {
			line := tagScanner.Text()
			parseImageNameIntoMap(line, tagSourceMap)
		}
	}
	return tagSourceMap
}

func extractComponentsFromCycloneJSON(bomJSON map[string]interface{}, tagSourceMap map[string]string) map[string]string {
	var bomComponents []interface{}
	if components, ok := bomJSON["components"]; ok {
		bomComponents = components.([]interface{})
	} else {
		fmt.Println("Error: CycloneDX BOM components are empty!")
		os.Exit(1)
	}

	// bomComponents := bomJSON["components"].([]interface{})
	for _, bomc := range bomComponents {
		// check that type is container
		if bomc.(map[string]interface{})["type"] == "container" {

			resolvedImage := false

			// name is a mandatory field in cyclonedx spec
			contName := bomc.(map[string]interface{})["name"].(string)
			// version field may contain the tag
			contVersion := ""
			if bomc.(map[string]interface{})["version"] != nil {
				contVersion = bomc.(map[string]interface{})["version"].(string)
			}
			// Check if there's a containerSafeVersion property - use that instead for Docker tags
			if properties, ok := bomc.(map[string]interface{})["properties"].([]interface{}); ok {
				for _, prop := range properties {
					if propMap, ok := prop.(map[string]interface{}); ok {
						if propMap["name"] == "reliza:containerSafeVersion" {
							if safeVersion, ok := propMap["value"].(string); ok {
								contVersion = safeVersion
								break
							}
						}
					}
				}
			}

			// 1st try to parse purl if present

			if bomc.(map[string]interface{})["purl"] != nil {
				purl := bomc.(map[string]interface{})["purl"].(string)
				// sample purl pkg:docker/test-cont@sha256:testsha256hash?repository_url=123.dkr.ecr.us-east-1.amazonaws.com
				// remove pkg:docker/ thing first - must be there
				purl = strings.ReplaceAll(purl, "pkg:docker/", "")
				// check if the image is not on docker hub - split by ?repository_url= if present, otherewise repository is docker hub (ignore)
				purlImageName := purl
				if strings.Contains(purl, "?repository_url=") {
					purlImageName = strings.Split(purl, "?repository_url=")[1] + "/" + strings.Split(purl, "?repository_url=")[0]
				}
				parseImageNameIntoMap(purlImageName, tagSourceMap)
				resolvedImage = true
			}
			if !resolvedImage && bomc.(map[string]interface{})["hashes"] != nil {
				// if purl is not set - use name and hash if present, but only if hashes contain SHA-256 algorithm
				for _, hashEntry := range bomc.(map[string]interface{})["hashes"].([]interface{}) {
					alg := hashEntry.(map[string]interface{})["alg"].(string)
					if strings.Compare(alg, "SHA-256") == 0 {
						// take name and attach hash, include version/tag if present
						fullImageName := stripImageHashTag(contName)
						if len(contVersion) > 0 {
							fullImageName += ":" + contVersion
						}
						fullImageName += "@sha256:" + hashEntry.(map[string]interface{})["content"].(string)
						parseImageNameIntoMap(fullImageName, tagSourceMap)
						resolvedImage = true
						break
					}
				}
			}
			if !resolvedImage {
				// if both purl and hashes are not set - use only name and treat it same as text file case
				parseImageNameIntoMap(contName, tagSourceMap)
			}
		}
	}
	return tagSourceMap
}

/**
* This adds value into tag source map based on image name
 */
func parseImageNameIntoMap(imageName string, tagSourceMap map[string]string) {
	strippedImageName := stripImageHashTag(imageName)
	tagSourceMap[strippedImageName] = imageName
}

func stripImageHashTag(imageName string) string {
	strippedImageName := imageName
	strippedImageName = strings.Replace(strippedImageName, "http://", "", -1)
	strippedImageName = strings.Replace(strippedImageName, "https://", "", -1)
	strippedImageName = strings.Replace(strippedImageName, "oci://", "", -1)
	if strings.Contains(strippedImageName, "@") {
		sourceTagSplit := strings.Split(strippedImageName, "@")
		strippedImageName = sourceTagSplit[0]
	}
	if strings.Contains(strippedImageName, ":") {
		sourceTagSplit := strings.SplitN(strippedImageName, ":", 2)
		strippedImageName = sourceTagSplit[0]
	}
	return strippedImageName
}

func scanTags(replaceTagsVars ReplaceTagsVars) map[string]string {
	tagSourceMap := map[string]string{}
	if replaceTagsVars.TagSourceFile != "" {
		tagSourceMap = scanTagFile(replaceTagsVars.TagSourceFile, replaceTagsVars.TypeVal)
	} else if len(replaceTagsVars.Product) > 0 {
		cycloneBytes := getProductObomV1(replaceTagsVars.Product, replaceTagsVars.Environment, replaceTagsVars.Version)
		var bomJSON map[string]interface{}
		json.Unmarshal(cycloneBytes, &bomJSON)
		extractComponentsFromCycloneJSON(bomJSON, tagSourceMap)
	} else if len(replaceTagsVars.Environment) > 0 {
		// ReARM has no org-wide "everything approved for an environment" view;
		// environment selection is per product.
		fmt.Println("Error: --env requires --product (the latest release of that product approved for the environment is used)")
		os.Exit(1)
	} else if len(replaceTagsVars.Instance) > 0 || len(replaceTagsVars.InstanceURI) > 0 || strings.HasPrefix(replaceTagsVars.ApiKeyId, "INSTANCE__") || strings.HasPrefix(replaceTagsVars.ApiKeyId, "CLUSTER__") {
		cycloneBytes := getInstanceRevisionCycloneDxExportV1(replaceTagsVars.ApiKeyId, replaceTagsVars.Instance, replaceTagsVars.Revision, replaceTagsVars.InstanceURI, replaceTagsVars.Namespace, replaceTagsVars.StateType)
		var bomJSON map[string]interface{}
		json.Unmarshal(cycloneBytes, &bomJSON)
		extractComponentsFromCycloneJSON(bomJSON, tagSourceMap)
	} else {
		fmt.Println("Scan Tags Failed! specify either tagsource, instance, or product with version or env")
		os.Exit(1)
	}
	return tagSourceMap
}

// Product OBOM for tag replacement. An exact --version wins (and --env is then
// ignored); otherwise the latest ASSEMBLED release approved for the environment
// on the product's base feature set. A policy disapproval does not revoke an
// environment approval; only an admin override removes it.
func getProductObomV1(product string, environment string, version string) []byte {
	if len(product) <= 0 || (len(version) <= 0 && len(environment) <= 0) {
		fmt.Println("Error: --product (UUID or unique name) and either --version or --env must be provided!")
		os.Exit(1)
	}
	var query string
	var variables map[string]interface{}
	var field string
	if len(version) > 0 {
		query = rearm.GetReleaseByReleaseVersionProgrammatic_Operation
		variables = map[string]interface{}{"version": version, "componentId": product}
		field = "getReleaseByReleaseVersionProgrammatic"
	} else {
		query = rearm.GetLatestReleaseProgrammaticCdx_Operation
		// Tag replacement must never pick a cancelled or rejected release that
		// was once approved, so the lifecycle floor is pinned to ASSEMBLED.
		variables = map[string]interface{}{"GetLatestReleaseInput": map[string]interface{}{
			"component":           product, // uuid or unique name; ReARM resolves it
			"approvedEnvironment": strings.ToUpper(environment),
			"lifecycle":           "ASSEMBLED",
		}}
		field = "getLatestReleaseProgrammaticCdx"
	}

	data, err := sendGraphQLRequest(query, variables)
	if err != nil {
		printGqlError(err)
		os.Exit(1)
	}

	if result, ok := data[field].(string); ok {
		return []byte(result)
	}
	return []byte("")
}

type KeyValueSorted struct {
	Key    string
	Value  Substitution
	Length int
}
