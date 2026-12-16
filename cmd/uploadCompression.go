/*
The MIT License (MIT)

Copyright (c) 2019 - 2026 Reliza Incorporated. https://reliza.io
*/

package cmd

import (
	"fmt"
	"os"
	"sync"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// Compressed uploads (task TPF-284). rearm-client-go sends a large text file of an artifact as one
// gzip stream inside its multipart part when the server supports it; the CLI only switches that off
// on request, prints what the client did with each file under --debug, and keeps the last report
// for the messages of a refused upload (client.go).

// uploadCompressionFlag is the root persistent flag; through the existing binding it is also the
// config file key of the same name and the environment variable uploadCompressionEnv.
const (
	uploadCompressionFlag = "upload-compression"
	uploadCompressionEnv  = "REARM_UPLOAD_COMPRESSION"
)

// uploadCompressionSetting is the value of --upload-compression.
type uploadCompressionSetting string

const (
	// uploadCompressionAuto: compress what the client decides to compress (the default).
	uploadCompressionAuto uploadCompressionSetting = "auto"
	// uploadCompressionOff: send every file as it is, and never read the server's schema for it.
	uploadCompressionOff uploadCompressionSetting = "off"
)

// errUploadCompressionValue is the usage error of any other value.
var errUploadCompressionValue = fmt.Errorf("must be %s or %s", uploadCompressionAuto, uploadCompressionOff)

// uploadCompression is the setting of this invocation.
var uploadCompression = uploadCompressionAuto

func (s *uploadCompressionSetting) String() string { return string(*s) }

func (s *uploadCompressionSetting) Type() string { return "string" }

func (s *uploadCompressionSetting) Set(v string) error {
	switch uploadCompressionSetting(v) {
	case uploadCompressionAuto, uploadCompressionOff:
		*s = uploadCompressionSetting(v)
		return nil
	}
	return errUploadCompressionValue
}

const uploadCompressionUsage = "Compressed uploads: auto sends text files of at least 100 KB (json, xml, txt, md, yaml, yml, csv, tsv, sarif, spdx, rdf, html, htm, log, jsonl, ndjson, svg) gzip-compressed when the server supports it; off sends every file as it is. Also REARM_UPLOAD_COMPRESSION, or upload-compression in a YAML config file"

// uploadClientOptions are the rearm-client-go options of the setting: the observer always, the
// switch when off.
func uploadClientOptions() []rearm.Option {
	opts := []rearm.Option{rearm.WithUploadObserver(observeUpload)}
	if uploadCompression == uploadCompressionOff {
		opts = append(opts, rearm.WithoutUploadCompression())
	}
	return opts
}

// lastUpload is the report of the last request an upload sent (a raw resend replaces the first).
var lastUpload struct {
	mu     sync.Mutex
	report rearm.UploadReport
}

// observeUpload keeps the report and, with --debug true, prints one line per file part on stderr.
func observeUpload(r rearm.UploadReport) {
	lastUpload.mu.Lock()
	lastUpload.report = r
	lastUpload.mu.Unlock()
	if debug != "true" {
		return
	}
	for _, f := range r.Files {
		fmt.Fprintln(os.Stderr, uploadDebugLine(f))
	}
}

// uploadDebugLine is the --debug line of one file part.
func uploadDebugLine(f rearm.UploadedFile) string {
	if f.Outcome == rearm.UploadSentGzip {
		return fmt.Sprintf("upload compression: %s %d -> %d bytes (gzip)", f.Filename, f.OriginalBytes, f.SentBytes)
	}
	return fmt.Sprintf("upload compression: %s %d bytes sent as is (%s)", f.Filename, f.OriginalBytes, rawUploadReason(f.Outcome))
}

// rawUploadReasons name why a file went as it is. A file the CLI hands over is always seekable, so
// not seekable shares the words of a file bound where the client does not compress.
var rawUploadReasons = map[rearm.UploadOutcome]string{
	rearm.UploadRawBelowThreshold:  fmt.Sprintf("below %d bytes", rearm.UploadCompressionThreshold),
	rearm.UploadRawFormat:          "format not compressed",
	rearm.UploadRawNotSmaller:      "not smaller compressed",
	rearm.UploadRawServer:          "server does not support compressed uploads",
	rearm.UploadRawSwitchedOff:     "switched off",
	rearm.UploadRawNotArtifactFile: "not a file this CLI can compress",
	rearm.UploadRawNotSeekable:     "not a file this CLI can compress",
}

func rawUploadReason(o rearm.UploadOutcome) string {
	if reason, ok := rawUploadReasons[o]; ok {
		return reason
	}
	// an outcome a later client adds
	return string(o)
}

// lastUploadSize is the sum of the original sizes of the files of the last upload request, and
// whether at least one of them went compressed.
func lastUploadSize() (unpacked int64, compressed bool) {
	lastUpload.mu.Lock()
	defer lastUpload.mu.Unlock()
	for _, f := range lastUpload.report.Files {
		if f.OriginalBytes > 0 {
			unpacked += f.OriginalBytes
		}
		if f.Outcome == rearm.UploadSentGzip {
			compressed = true
		}
	}
	return unpacked, compressed
}

// exitOnUploadCompressionValue makes a value from the environment or the config file that Set
// refused a usage error before any request, as the flag parser does for a command-line value
// (bindFlags applies those values with Set and ignores its error for every other flag).
func exitOnUploadCompressionValue(cmd *cobra.Command, value string, err error) {
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "Error: invalid argument %q for %q flag (from %s or the config file): %v\n", value, "--"+uploadCompressionFlag, uploadCompressionEnv, err)
	fmt.Fprint(os.Stderr, cmd.UsageString())
	os.Exit(1)
}
