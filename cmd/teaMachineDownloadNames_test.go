package cmd

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/oolong-project/tea-client-go/teaapi"
	"github.com/spf13/cobra"
)

// The download verb's --file-names (task TPF-353, design section 4, rows T-4600 to T-4611).
// Every expected name and document is written out here; none is computed by the code under
// test.

// teaNamesGoldenDL is the fixture of TestTeaMachineDownloadGolden: three artifacts, five
// formats, the bodies one to five. listing, when not nil, records the directory while the
// first file is served.
func teaNamesGoldenDL(t *testing.T, listing func(names []string)) *teaDL {
	d := newTeaDL(t)
	first := teaBody("one")
	if listing != nil {
		first = func(w http.ResponseWriter, q *http.Request) {
			listing(teaNamesDir(d.dir))
			teaBody("one")(w, q)
		}
	}
	d.art(teaArtProd, 1, "BOM", `"Build SBOM"`,
		d.server(teaArtProd, 1, "application/vnd.cyclonedx+json", first, teaSums("SHA-256", teaSumSHA256("one"))),
		d.externalBody("/a.xml", "application/vnd.cyclonedx+xml", "two"))
	d.art(teaArtComp1, 2, "VULNERABILITIES", "",
		d.server(teaArtComp1, 2, "application/vnd.cyclonedx+json", teaBody("three"), teaSums("SHA-256", teaSumSHA256("three"), "SHA-512", teaSumSHA512("three"))),
		d.external("/b.json", "application/json", teaBody("four"), teaSums("SHA-256", teaSumSHA256("four"))))
	d.art(teaArt3, 1, "OTHER", `"notes"`, d.serverBody(teaArt3, 1, "text/plain", "five"))
	return d
}

// teaNamesGoldenManifest is the manifest of TestTeaMachineDownloadGolden with the five
// fileName values given.
func teaNamesGoldenManifest(d *teaDL, names [5]string) string {
	server := func(id string, v int, media string) string {
		return d.f.root + "/v1.0.0/artifact/" + id + "/" + strconv.Itoa(v) + "/download?mediaType=" + strings.NewReplacer("/", "%2F", "+", "%2B").Replace(media)
	}
	row := func(n int, id string, v int, name, typ, media, source, url, sums string, size int, algs string) string {
		return `{"number":` + strconv.Itoa(n) + `,"artifactUuid":"` + id + `","artifactVersion":` + strconv.Itoa(v) + `,"artifactName":` + name +
			`,"artifactType":"` + typ + `","artifactCreatedDate":"2026-01-10T08:05:00Z","mediaType":"` + media + `","description":null,"source":"` + source +
			`","sourceUrl":"` + url + `","signatureUrl":null,"checksums":` + sums + `,"status":"VERIFIED","fileName":"` + names[n-1] +
			`","sizeBytes":` + strconv.Itoa(size) + `,"responseMediaType":"application/octet-stream","verifiedAlgorithms":` + algs +
			`,"reason":null,"message":null,"address":null,"addressClass":null}`
	}
	return `{"formatVersion":1,"kind":"TEA_DOWNLOAD_MANIFEST","server":{"rootUrl":"` + d.f.root + `","apiVersion":"1.0.0"},` +
		`"release":{"kind":"COMPONENT_RELEASE","uuid":"` + teaCR1 + `"},` +
		`"collection":{"uuid":"` + teaCR1 + `","version":2,"createdDate":"2026-01-16T10:00:00Z","belongsTo":"COMPONENT_RELEASE","updateReason":{"type":"ARTIFACT_ADDED","comment":null}},` +
		`"files":[` +
		row(1, teaArtProd, 1, `"Build SBOM"`, "BOM", "application/vnd.cyclonedx+json", "SERVER", server(teaArtProd, 1, "application/vnd.cyclonedx+json"), teaSums("SHA-256", teaSumSHA256("one")), 3, `["SHA-256"]`) + "," +
		row(2, teaArtProd, 1, `"Build SBOM"`, "BOM", "application/vnd.cyclonedx+xml", "EXTERNAL", d.cdn.origin+"/a.xml", teaSums("SHA-256", teaSumSHA256("two")), 3, `["SHA-256"]`) + "," +
		row(3, teaArtComp1, 2, "null", "VULNERABILITIES", "application/vnd.cyclonedx+json", "SERVER", server(teaArtComp1, 2, "application/vnd.cyclonedx+json"), teaSums("SHA-256", teaSumSHA256("three"), "SHA-512", teaSumSHA512("three")), 5, `["SHA-256","SHA-512"]`) + "," +
		row(4, teaArtComp1, 2, "null", "VULNERABILITIES", "application/json", "EXTERNAL", d.cdn.origin+"/b.json", teaSums("SHA-256", teaSumSHA256("four")), 4, `["SHA-256"]`) + "," +
		row(5, teaArt3, 1, `"notes"`, "OTHER", "text/plain", "SERVER", server(teaArt3, 1, "text/plain"), teaSums("SHA-256", teaSumSHA256("five")), 4, `["SHA-256"]`) +
		`],"summary":{"verified":5,"failed":0,"notAttempted":0,"notSelected":0,"bytesReceived":19},"stoppedBy":"END"}`
}

// teaNamesDir lists the names in a directory (os.ReadDir sorts them).
func teaNamesDir(dir string) []string {
	es, _ := os.ReadDir(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// teaNamesServe answers body with the given response headers.
func teaNamesServe(body, contentType, disposition string) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", contentType)
		if disposition != "" {
			w.Header().Set("Content-Disposition", disposition)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write([]byte(body))
	}
}

func (d *teaDL) wantListing(what, want string) {
	d.t.Helper()
	if got := strings.Join(d.files(), ","); got != want {
		d.t.Errorf("%s: directory\n got %s\nwant %s", what, got, want)
	}
}

func (d *teaDL) wantFileName(doc map[string]any, i int, want string) {
	d.t.Helper()
	if got := d.row(doc, i, "fileName"); got != want {
		d.t.Errorf("row %d: fileName %v, want %s", i+1, got, want)
	}
}

func TestTeaMachineDownloadNamesExplicitNumberedIsTheDefault(t *testing.T) { // T-4600
	for _, args := range [][]string{nil, {"--file-names", "numbered"}} {
		d := teaNamesGoldenDL(t, nil)
		d.r.want(d.run(args...), teaExitOK)
		d.r.golden(teaNamesGoldenManifest(d, [5]string{"000001.bin", "000002.bin", "000003.bin", "000004.bin", "000005.bin"}))
		d.wantListing(strings.Join(args, " "), "000001.bin,000002.bin,000003.bin,000004.bin,000005.bin")
	}
	var mu sync.Mutex
	var seen []string
	d := teaNamesGoldenDL(t, func(names []string) {
		mu.Lock()
		seen = names
		mu.Unlock()
	})
	d.r.want(d.run("--file-names", "numbered"), teaExitOK)
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(seen, ",") != "000001.bin.part" {
		t.Errorf("while the first file was received the directory held %v, want 000001.bin.part alone", seen)
	}
}

func TestTeaMachineDownloadNamesFlag(t *testing.T) { // T-4601
	// (a) a value that is neither numbered nor named
	for _, args := range [][]string{{"--file-names", "Named"}, {"--file-names", "NAMED"}, {"--file-names", "uuid"},
		{"--file-names", "numbered,named"}, {"--file-names="}} {
		d := newTeaDL(t)
		d.art(teaArtProd, 1, "BOM", "", d.serverBody(teaArtProd, 1, "application/json", "x"))
		e := d.r.wantFail(d.run(args...), teaExitUsage, teaReasonUsage)
		if e["message"] != "--file-names must be numbered or named" {
			t.Errorf("%v: message %v", args, e["message"])
		}
		teaNoRequests(t, d.f, d.cdn)
		if _, err := os.Lstat(d.dir); !os.IsNotExist(err) {
			t.Errorf("%v: the directory was created", args)
		}
	}
	// (b) a verb that does not have the flag
	r := newTeaMRow(t)
	f := r.fixture("tea.example.com", true)
	e := r.wantFail(r.exec(teaVerbRelease, "--api-root", f.root, "--component-release", teaCR1, "--file-names", "named"), teaExitUsage, teaReasonUsage)
	if e["message"] != "unknown flag: --file-names" {
		t.Errorf("release: message %v", e["message"])
	}
	teaNoRequests(t, f)
	// (c) the default, and only download has the flag
	if in := teaFlagsOf(t, teaVerbDownload); in.fileNames != "numbered" {
		t.Errorf("fileNames %q, want numbered", in.fileNames)
	}
	for _, verb := range []teaMachineVerb{teaVerbResolve, teaVerbProduct, teaVerbComponent, teaVerbProducts, teaVerbComponents, teaVerbReleases, teaVerbRelease, teaVerbDownload} {
		c := &cobra.Command{Use: string(verb)}
		addTeaMachineFlags(c, verb)
		fl := c.Flags().Lookup("file-names")
		switch {
		case verb == teaVerbDownload && (fl == nil || fl.DefValue != "numbered"):
			t.Errorf("download --file-names: %+v", fl)
		case verb != teaVerbDownload && fl != nil:
			t.Errorf("%s has --file-names", verb)
		}
	}
	// (d) both values are valid
	for _, v := range []string{"numbered", "named"} {
		if _, err := teaValidateArgs(t, teaVerbDownload, "--file-names", v); err != nil {
			t.Errorf("--file-names %s: %v", v, err)
		}
	}
}

func TestTeaMachineDownloadNamesExtensionTable(t *testing.T) { // T-4602
	for _, c := range []struct{ in, want string }{
		{"application/vnd.cyclonedx+json", ".cdx.json"},
		{"application/vnd.cyclonedx+xml", ".cdx.xml"},
		{"application/spdx+json", ".spdx.json"},
		{"text/spdx", ".spdx"},
		{"application/json", ".json"},
		{"application/xml", ".xml"},
		{"text/xml", ".xml"},
		{"application/pdf", ".pdf"},
		{"text/plain", ".txt"},
		{"application/csaf+json", ".json"},
		{"application/vnd.in-toto+json", ".json"},
		{"application/+json", ".json"},
		{"image/svg+xml", ".xml"},
		{"application/spdx+xml", ".xml"},
		{"APPLICATION/VND.CYCLONEDX+JSON", ".cdx.json"},
		{" Application/Json ; charset=utf-8", ".json"},
		{"text/plain;format=flowed", ".txt"},
		{"application/vnd.cyclonedx+json+xml", ".xml"},
		{"application/jsonx", ".bin"},
		{"application/x-json", ".bin"},
		{"text/json", ".bin"},
		{"application/octet-stream", ".bin"},
		{"text/html", ".bin"},
		{"application/vnd.cyclonedx", ".bin"},
		{"json", ".bin"},
		{"/json", ".bin"},
		{"application/", ".bin"},
		{"", ".bin"},
		{"../x", ".bin"},
		{"../../x+json", ".json"},
		{"text/plain/../x", ".bin"},
		{"application/json\nx", ".bin"},
	} {
		if got := teaFileExtension(c.in); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTeaMachineDownloadNamesEveryTableRow(t *testing.T) { // T-4603
	d := newTeaDL(t)
	media := []string{"application/vnd.cyclonedx+json", "application/vnd.cyclonedx+xml", "application/spdx+json", "text/spdx",
		"application/json", "application/csaf+json", "application/xml", "text/xml", "image/svg+xml", "application/pdf", "text/plain",
		"application/octet-stream", "", "Application/VND.CycloneDX+JSON; version=1.6"}
	for i, m := range media {
		id := "66666666-6666-4666-8666-6666666666" + strconv.Itoa(10+i)
		body := "body-" + strconv.Itoa(10+i)
		if i == 12 {
			d.art(id, 1, "OTHER", "", d.externalBody("/m22", m, body))
			continue
		}
		d.art(id, 1, "OTHER", "", d.serverBody(id, 1, m, body))
	}
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc := d.r.doc()
	want := []string{
		"66666666-6666-4666-8666-666666666610-r1.cdx.json",
		"66666666-6666-4666-8666-666666666611-r1.cdx.xml",
		"66666666-6666-4666-8666-666666666612-r1.spdx.json",
		"66666666-6666-4666-8666-666666666613-r1.spdx",
		"66666666-6666-4666-8666-666666666614-r1.json",
		"66666666-6666-4666-8666-666666666615-r1.json",
		"66666666-6666-4666-8666-666666666616-r1.xml",
		"66666666-6666-4666-8666-666666666617-r1.xml",
		"66666666-6666-4666-8666-666666666618-r1.xml",
		"66666666-6666-4666-8666-666666666619-r1.pdf",
		"66666666-6666-4666-8666-666666666620-r1.txt",
		"66666666-6666-4666-8666-666666666621-r1.bin",
		"66666666-6666-4666-8666-666666666622-r1.bin",
		"66666666-6666-4666-8666-666666666623-r1.cdx.json",
	}
	for i, name := range want {
		d.wantRow(doc, i, "VERIFIED", nil)
		d.wantFileName(doc, i, name)
	}
	if teaPath(doc, "summary.verified") != float64(14) {
		t.Errorf("summary %v", doc["summary"])
	}
	d.wantListing("listing", strings.Join(want, ","))
	if got := d.row(doc, 13, "mediaType"); got != "Application/VND.CycloneDX+JSON; version=1.6" {
		t.Errorf("row 14 mediaType %v", got)
	}
}

func TestTeaMachineDownloadNamesCollisions(t *testing.T) { // T-4604
	const a = "66666666-6666-4666-8666-666666666661"
	const b = "66666666-6666-4666-8666-666666666662"
	const c = "66666666-6666-4666-8666-666666666663"
	collection := func() *teaDL {
		d := newTeaDL(t)
		d.art(a, 1, "BOM", "",
			d.serverBody(a, 1, "application/json", "a-json"),
			d.serverBody(a, 1, "application/csaf+json", "a-csaf"),
			d.serverBody(a, 1, "application/vnd.cyclonedx+xml", "a-cdx"))
		d.art(b, 1, "VULNERABILITIES", "", d.serverBody(b, 1, "application/json", "b-json"))
		return d
	}
	// (a) no selection: the twins carry their row number, the others do not
	d := collection()
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc := d.r.doc()
	for i, name := range []string{a + "-r1-1.json", a + "-r1-2.json", a + "-r1.cdx.xml", b + "-r1.json"} {
		d.wantRow(doc, i, "VERIFIED", nil)
		d.wantFileName(doc, i, name)
	}
	d.wantListing("(a)", "66666666-6666-4666-8666-666666666661-r1-1.json,66666666-6666-4666-8666-666666666661-r1-2.json,"+
		"66666666-6666-4666-8666-666666666661-r1.cdx.xml,66666666-6666-4666-8666-666666666662-r1.json")
	// (b) a narrower selection gives the same name
	d = collection()
	d.r.want(d.run("--file-names", "named", "--media-type", "application/csaf+json"), teaExitOK)
	doc = d.r.doc()
	d.wantRow(doc, 0, "NOT_SELECTED", nil)
	d.wantRow(doc, 1, "VERIFIED", nil)
	d.wantRow(doc, 2, "NOT_SELECTED", nil)
	d.wantRow(doc, 3, "NOT_SELECTED", nil)
	d.wantFileName(doc, 1, "66666666-6666-4666-8666-666666666661-r1-2.json")
	d.wantListing("(b)", "66666666-6666-4666-8666-666666666661-r1-2.json")
	// (c) one media type twice, parameters aside
	d = newTeaDL(t)
	d.art(c, 1, "OTHER", "", d.serverBody(c, 1, "text/plain", "c-1"), d.serverBody(c, 1, "text/plain; charset=utf-8", "c-2"))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	d.wantListing("(c)", "66666666-6666-4666-8666-666666666663-r1-1.txt,66666666-6666-4666-8666-666666666663-r1-2.txt")
	// (d) one artifact revision listed twice
	d = newTeaDL(t)
	d.art(a, 1, "BOM", "", d.serverBody(a, 1, "application/pdf", "same"))
	d.art(a, 1, "BOM", "", d.serverBody(a, 1, "application/pdf", "same"))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc = d.r.doc()
	d.wantRow(doc, 0, "VERIFIED", nil)
	d.wantRow(doc, 1, "VERIFIED", nil)
	d.wantListing("(d)", "66666666-6666-4666-8666-666666666661-r1-1.pdf,66666666-6666-4666-8666-666666666661-r1-2.pdf")
	for _, name := range []string{"66666666-6666-4666-8666-666666666661-r1-1.pdf", "66666666-6666-4666-8666-666666666661-r1-2.pdf"} {
		if b, err := os.ReadFile(filepath.Join(d.dir, name)); err != nil || string(b) != "same" {
			t.Errorf("(d) %s: %q %v", name, b, err)
		}
	}
}

func TestTeaMachineDownloadNamesRule(t *testing.T) { // T-4605
	const a = "66666666-6666-4666-8666-666666666661"
	const b = "66666666-6666-4666-8666-666666666662"
	const z = "00000000-0000-0000-0000-000000000000"
	cases := []struct {
		id      string
		version int
		media   string
		want    string
	}{
		{a, 1, "application/json", "66666666-6666-4666-8666-666666666661-r1-1.json"},
		{a, 1, "application/ld+json", "66666666-6666-4666-8666-666666666661-r1-2.json"},
		{a, 1, "application/json;x=1", "66666666-6666-4666-8666-666666666661-r1-3.json"},
		{a, 11, "application/json", "66666666-6666-4666-8666-666666666661-r11.json"},
		{a, 1, "application/xml", "66666666-6666-4666-8666-666666666661-r1.xml"},
		{a, 0, "application/json", "66666666-6666-4666-8666-666666666661-r0.json"},
		{a, -1, "application/json", "66666666-6666-4666-8666-666666666661-r-1-7.json"},
		{a, -1, "application/x+json", "66666666-6666-4666-8666-666666666661-r-1-8.json"},
		{a, -11, "application/json", "66666666-6666-4666-8666-666666666661-r-11.json"},
		{z, 1, "", "00000000-0000-0000-0000-000000000000-r1.bin"},
		{b, 1, "text/plain", "66666666-6666-4666-8666-666666666662-r1.txt"},
		{a, 1, "text/plain", "66666666-6666-4666-8666-666666666661-r1.txt"},
		{a, 2147483647, "application/pdf", "66666666-6666-4666-8666-666666666661-r2147483647.pdf"},
	}
	rows := make([]teaDownloadRow, len(cases))
	for i, c := range cases {
		rows[i] = teaDownloadRow{file: teaManifestFile{Number: i + 1},
			artifact: teaapi.Artifact{Uuid: uuid.MustParse(c.id), Version: c.version},
			format:   teaapi.ArtifactFormat{MediaType: c.media}}
	}
	teaRowNames(teaFileNamesNamed, rows)
	seen := map[string]int{}
	for i, c := range cases {
		if rows[i].name != c.want {
			t.Errorf("row %d: %q, want %q", i+1, rows[i].name, c.want)
		}
		if j, ok := seen[rows[i].name]; ok {
			t.Errorf("rows %d and %d share the name %q", j, i+1, rows[i].name)
		}
		seen[rows[i].name] = i + 1
	}
}

func TestTeaMachineDownloadNamesUpperCaseUUID(t *testing.T) { // T-4606
	d := newTeaDL(t)
	d.art("ABCDEF01-2345-4678-9ABC-DEF012345678", 1, "BOM", "",
		d.serverBody("abcdef01-2345-4678-9abc-def012345678", 1, "application/vnd.cyclonedx+json", "x"))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc := d.r.doc()
	d.wantRow(doc, 0, "VERIFIED", nil)
	if got := d.row(doc, 0, "artifactUuid"); got != "abcdef01-2345-4678-9abc-def012345678" {
		t.Errorf("artifactUuid %v", got)
	}
	d.wantFileName(doc, 0, "abcdef01-2345-4678-9abc-def012345678-r1.cdx.json")
	d.wantListing("listing", "abcdef01-2345-4678-9abc-def012345678-r1.cdx.json")
}

func TestTeaMachineDownloadNamesHostileStrings(t *testing.T) { // T-4607
	d := newTeaDL(t)
	parent := filepath.Dir(d.dir)
	evil := `attachment; filename="../../evil"`
	d.art(teaArtProd, 1, "BOM", `"../../etc/passwd"`,
		d.server(teaArtProd, 1, "../x+json", teaNamesServe("one", "text/html", evil), teaSums("SHA-256", teaSumSHA256("one"))),
		teaEscapedExternal(d, teaNamesServe("two", "application/octet-stream", evil), teaSums("SHA-256", teaSumSHA256("two"))))
	d.art(teaArtComp1, 1, "OTHER", "",
		d.server(teaArtComp1, 1, "text/plain", teaNamesServe("three", "application/pdf", `attachment; filename="report.pdf"`), teaSums("SHA-256", teaSumSHA256("three"))))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc := d.r.doc()
	for i := 0; i < 3; i++ {
		d.wantRow(doc, i, "VERIFIED", nil)
	}
	d.wantListing("listing", "66666666-6666-4666-8666-666666666661-r1.bin,66666666-6666-4666-8666-666666666661-r1.json,66666666-6666-4666-8666-666666666662-r1.txt")
	if es := teaNamesDir(parent); strings.Join(es, ",") != "out" {
		t.Errorf("the parent lists %v", es)
	}
	if d.row(doc, 0, "artifactName") != "../../etc/passwd" || d.row(doc, 0, "mediaType") != "../x+json" {
		t.Errorf("server strings not kept as data: %v", doc["files"])
	}
	if got := d.row(doc, 2, "responseMediaType"); got != "application/pdf" {
		t.Errorf("row 3 responseMediaType %v", got)
	}
	d.wantFileName(doc, 2, "66666666-6666-4666-8666-666666666662-r1.txt")
}

func TestTeaMachineDownloadNamesPartFile(t *testing.T) { // T-4608
	const a = "66666666-6666-4666-8666-666666666661"
	// (a) the part file is the name and .part
	var mu sync.Mutex
	var seen []string
	d := newTeaDL(t)
	d.art(a, 1, "BOM", "",
		d.server(a, 1, "application/vnd.cyclonedx+json", func(w http.ResponseWriter, q *http.Request) {
			names := teaNamesDir(d.dir)
			mu.Lock()
			seen = names
			mu.Unlock()
			teaBody("one")(w, q)
		}, teaSums("SHA-256", teaSumSHA256("one"))),
		d.serverBody(a, 1, "application/vnd.cyclonedx+xml", "two"))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	mu.Lock()
	if strings.Join(seen, ",") != "66666666-6666-4666-8666-666666666661-r1.cdx.json.part" {
		t.Errorf("(a) while the file was received the directory held %v", seen)
	}
	mu.Unlock()
	d.wantListing("(a)", "66666666-6666-4666-8666-666666666661-r1.cdx.json,66666666-6666-4666-8666-666666666661-r1.cdx.xml")
	for _, name := range d.files() {
		if st, err := os.Stat(filepath.Join(d.dir, name)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("(a) %s: %v %v", name, st, err)
		}
	}
	// (b) a failed file is removed and has no name
	d = newTeaDL(t)
	d.art(a, 1, "BOM", "",
		d.serverBody(a, 1, "application/vnd.cyclonedx+json", "one"),
		d.server(a, 1, "application/vnd.cyclonedx+xml", teaBody("tampered"), teaSums("SHA-256", teaSumSHA256("original"))))
	d.r.want(d.run("--file-names", "named"), teaExitPartial)
	doc := d.r.doc()
	d.wantRow(doc, 1, "FAILED", "CHECKSUM_MISMATCH")
	if d.row(doc, 1, "fileName") != nil {
		t.Errorf("(b) fileName %v", d.row(doc, 1, "fileName"))
	}
	d.wantListing("(b)", "66666666-6666-4666-8666-666666666661-r1.cdx.json")
	// (c) a link at the part file's path is never followed
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	d = newTeaDL(t)
	d.art(a, 1, "BOM", "",
		d.server(a, 1, "application/vnd.cyclonedx+json", func(w http.ResponseWriter, q *http.Request) {
			_ = os.Symlink(outside, filepath.Join(d.dir, "66666666-6666-4666-8666-666666666661-r1.cdx.xml.part"))
			teaBody("one")(w, q)
		}, teaSums("SHA-256", teaSumSHA256("one"))),
		d.serverBody(a, 1, "application/vnd.cyclonedx+xml", "two"))
	e := d.r.wantFail(d.run("--file-names", "named"), teaExitFailed, teaReasonLocalIO)
	if m, _ := e["message"].(string); !strings.Contains(m, "66666666-6666-4666-8666-666666666661-r1.cdx.xml.part") {
		t.Errorf("(c) message %q", m)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("(c) the file behind the link was written: %q", b)
	}
	if d.count(d.downloadPath(a, 1)) != 1 {
		t.Errorf("(c) the second file was requested")
	}
}

func TestTeaMachineDownloadNamesChangeOnlyTheFileName(t *testing.T) { // T-4609
	d := teaNamesGoldenDL(t, nil)
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	names := [5]string{
		"66666666-6666-4666-8666-666666666661-r1.cdx.json",
		"66666666-6666-4666-8666-666666666661-r1.cdx.xml",
		"66666666-6666-4666-8666-666666666662-r2.cdx.json",
		"66666666-6666-4666-8666-666666666662-r2.json",
		"66666666-6666-4666-8666-666666666663-r1.txt",
	}
	d.r.golden(teaNamesGoldenManifest(d, names))
	d.wantListing("listing", strings.Join(names[:], ","))
	for i, body := range []string{"one", "two", "three", "four", "five"} {
		p := filepath.Join(d.dir, names[i])
		b, err := os.ReadFile(p)
		st, _ := os.Stat(p)
		if err != nil || string(b) != body || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if st, _ := os.Stat(d.dir); st.Mode().Perm() != 0o700 {
		t.Errorf("directory mode %v", st.Mode().Perm())
	}
}

func TestTeaMachineDownloadNamesManifestSize(t *testing.T) { // T-4610
	const rootURL = "https://tea.example.com/tea"
	selected := teaManifestFile{Number: 1, ArtifactUUID: teaArtProd, ArtifactVersion: 1, ArtifactType: "BOM", ArtifactCreatedDate: "2026-01-10T08:05:00Z",
		MediaType: "a/b", Source: teaFileSourceServer, SourceURL: "https://tea.example.com/x", Checksums: []teaChecksumJSON{}, Status: teaFileNotSelected,
		VerifiedAlgorithms: []string{}}
	other := selected
	other.Number = 2
	other.ArtifactVersion = 2
	doc := teaManifestDoc{FormatVersion: 1, Kind: teaDocManifest, Server: teaServerJSON{RootURL: rootURL, APIVersion: "1.0.0"},
		Release: teaManifestRelease{Kind: teaReleaseKindComponent, UUID: teaCR1},
		Collection: teaManifestCollection{UUID: teaCR1, Version: 2, CreatedDate: "2026-01-16T10:00:00Z", BelongsTo: "COMPONENT_RELEASE",
			UpdateReason: teaUpdateReasonJSON{Type: "ARTIFACT_ADDED"}},
		Files: []teaManifestFile{}, StoppedBy: teaDownloadEnd}
	rows := []teaDownloadRow{{file: selected, selected: true, name: "66666666-6666-4666-8666-666666666661-r1.cdx.json"}, {file: other, selected: false}}

	worst := func(fileName string) string {
		head := `{"number":1,"artifactUuid":"` + teaArtProd + `","artifactVersion":1` +
			`,"artifactName":null,"artifactType":"BOM","artifactCreatedDate":"2026-01-10T08:05:00Z","mediaType":"a/b","description":null,` +
			`"source":"SERVER","sourceUrl":"https://tea.example.com/x","signatureUrl":null,"checksums":[],`
		unselected := `{"number":2,"artifactUuid":"` + teaArtProd + `","artifactVersion":2` +
			`,"artifactName":null,"artifactType":"BOM","artifactCreatedDate":"2026-01-10T08:05:00Z","mediaType":"a/b","description":null,` +
			`"source":"SERVER","sourceUrl":"https://tea.example.com/x","signatureUrl":null,"checksums":[],` +
			`"status":"NOT_SELECTED","fileName":null,"sizeBytes":null,"responseMediaType":null,"verifiedAlgorithms":[],"reason":null,"message":null,"address":null,"addressClass":null}`
		row := head + `"status":"NOT_ATTEMPTED","fileName":"` + fileName + `","sizeBytes":9223372036854775807,"responseMediaType":"` + strings.Repeat(`\u0026`, 255) +
			`","verifiedAlgorithms":["SHA-1","SHA-256","SHA-384","SHA-512","SHA3-256","SHA3-384","SHA3-512","BLAKE2b-256","BLAKE2b-384","BLAKE2b-512"],` +
			`"reason":"NO_ACCEPTABLE_FORMAT","message":"` + strings.Repeat(`\u003c`, 1024) + `","address":"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff","addressClass":"CLOUD_METADATA"}`
		return `{"formatVersion":1,"kind":"TEA_DOWNLOAD_MANIFEST","server":{"rootUrl":"` + rootURL + `","apiVersion":"1.0.0"},` +
			`"release":{"kind":"COMPONENT_RELEASE","uuid":"` + teaCR1 + `"},` +
			`"collection":{"uuid":"` + teaCR1 + `","version":2,"createdDate":"2026-01-16T10:00:00Z","belongsTo":"COMPONENT_RELEASE","updateReason":{"type":"ARTIFACT_ADDED","comment":null}},` +
			`"files":[` + row + `,` + unselected + `],` +
			`"summary":{"verified":2147483647,"failed":2147483647,"notAttempted":2147483647,"notSelected":2147483647,"bytesReceived":9223372036854775807},` +
			`"stoppedBy":"TOTAL_BYTES"}`
	}
	named := int64(len(worst("66666666-6666-4666-8666-666666666661-r1.cdx.json")) + 1)
	numbered := int64(len(worst("000000.bin")) + 1)
	if named-numbered != 38 {
		t.Errorf("the named worst case is %d bytes more than the numbered one, want 38", named-numbered)
	}
	for _, c := range []struct {
		max int64
		ok  bool
	}{{named - 1, false}, {named, true}} {
		m := &teaMachineRun{in: teaMachineInputs{maxOutputBytes: c.max, fileNames: teaFileNamesNamed}}
		err := m.sizeManifest(doc, rows)
		if (err == nil) != c.ok {
			t.Errorf("a bound of %d (the worst case is %d bytes): %v", c.max, named, err)
		}
		var limit *teaLimitError
		if !c.ok && (!errors.As(err, &limit) || limit.reason != teaReasonOutputBytes) {
			t.Errorf("a bound of %d: %v, want OUTPUT_BYTES", c.max, err)
		}
	}
}

func TestTeaMachineDownloadNamesVersionBelowOne(t *testing.T) { // T-4611
	d := newTeaDL(t)
	d.art(teaArtProd, 0, "BOM", "", d.externalBody("/v0.json", "application/json", "zero"))
	d.r.want(d.run("--file-names", "named"), teaExitOK)
	doc := d.r.doc()
	d.wantRow(doc, 0, "VERIFIED", nil)
	if got := d.row(doc, 0, "artifactVersion"); got != float64(0) {
		t.Errorf("artifactVersion %v", got)
	}
	d.wantFileName(doc, 0, "66666666-6666-4666-8666-666666666661-r0.json")
	d.wantListing("listing", "66666666-6666-4666-8666-666666666661-r0.json")
}
