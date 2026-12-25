/*
The MIT License (MIT)

Copyright (c) 2020 - 2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files
(the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify,
merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished
to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE
FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/relizaio/rearm-client-go/catalog"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Medical device setup as code (task FDAW-505, FDAW-158 part 3; design FDAW-158 architecture round 9,
// 3.5):
//
//   rearm catalog apply -f catalog.yaml [--dry-run] [--no-source]
//   rearm catalog export [--component <name> ...] [-o catalog.yaml]
//   rearm medicaldevice set --component <name> [the answers as flags] [--dry-run]
//   rearm spec schema --kind CATALOG
//
// and the medical flags of createcomponent (G1, createComponentMedical) and the strict decode of
// addrelease --gudid-record (gudidRecordInput). The commands are thin over rearm-client-go's catalog
// package: a CATALOG file is decoded strictly there (an unknown key is refused before anything is
// sent), and the server decides every rule of the medicalDevice block.

var (
	catalogComponentNames []string
	specSchemaKind        string

	mdsComponent     string
	mdsType          string
	mdsDeviceClass   string
	mdsIssuingAgency string
	mdsUdiBearing    bool
	mdsBrandName     string
	mdsCompanyName   string
	mdsGmdnCode      string
	mdsEndOfSupport  string
	mdsEndOfLife     string
	mdsClearWindow   bool
	mdsFdaPremarket  string
	mdsSbomRecipe    string
	mdsDryRun        bool

	ccDeviceClass   string
	ccIssuingAgency string
	ccUdiBearing    bool
	ccBrandName     string
	ccCompanyName   string
	ccGmdnCode      string
)

var catalogCmd = &cobra.Command{
	Use:   "catalog",
	Short: "Components and products as a CATALOG file (apply / export), the Medical device setup included",
}

var catalogApplyCmd = &cobra.Command{
	Use:   "apply",
	Short: "Apply a CATALOG file (kind: CATALOG): components and products, with their medicalDevice blocks",
	Long: `Applies a CATALOG file: every entry the file lists, authoritative as the file says. Each
entry is applied on its own: an entry that fails is one ERROR line and rolls back alone, the
others land. The command exits 1 when the result holds an error, dry run or not, so CI can
gate on it.

The file is decoded strictly first: a key the CATALOG input does not have (a misspelt
medicalDevice key, say) prints the error and exits 1, and nothing is sent. The published
schema of the file is printed by ` + "`rearm spec schema --kind CATALOG`" + `.

Where the file comes from -- its repository, commit and path -- is read from git and recorded
on the components, unless --no-source.`,
	Run: func(cmd *cobra.Command, args []string) {
		runSpecApply("CATALOG")
	},
}

var catalogExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export the organization's components and products as a CATALOG file, medicalDevice included",
	Long: `Writes the organization's components and products as a CATALOG file, each with its
medicalDevice block when it has one, so the file applies again unchanged. With --component it
lists only those components and is not authoritative.`,
	Run: func(cmd *cobra.Command, args []string) {
		f, err := catalog.ExportCatalog(context.Background(), rearmClient(), catalogComponentNames)
		if err != nil {
			fail(describeError(err))
		}
		writeSpec(f)
	},
}

var medicalDeviceCmd = &cobra.Command{
	Use:   "medicaldevice",
	Short: "The Medical device setup of one component or product",
}

var medicalDeviceSetCmd = &cobra.Command{
	Use:   "set",
	Short: "Set the Medical device setup of one component or product through a one-entry CATALOG apply",
	Long: `Sets the Medical device setup of one component or product, as the Settings > Medical
device tab saves it, by applying a one-entry, non-authoritative CATALOG file built from the
flags. --dry-run shows the change the apply would make.

The issuing agency, UDI-bearing and the three GUDID defaults are declared whole, so the
command first exports the entry and fills every profile field you do not pass from it:
--gmdn-code X alone changes only the GMDN code. A component whose device class is NONE has no
setup in the export, so on it the profile is declared from the flags given: the profile such a
component may still keep is not carried back. The command reads before it writes: a change
made by someone else between the two can be overwritten for the profile fields; a CATALOG
file is the exact path.

--end-of-support and --end-of-life patch the device support window date by date (a date left
out keeps the stored one); --clear-support-window retracts it.

--fda-premarket and --sbom-recipe (ReARM Pro, products only) answer the FDA premarket question.
The FDA part of the export is sent again with the setup, and an answer equal to the stored one
changes nothing: the command never re-runs the organization steps for an answer that does not
change. To complete pending organization steps, use the Medical device tab. While FDA premarket
is off the export has no FDA part, and --fda-premarket ENABLED or --sbom-recipe is refused with
the reason.

A component that does not exist is created only with --type COMPONENT or PRODUCT; --type is
not used for one that exists.`,
	Run: func(cmd *cobra.Command, args []string) {
		runMedicalDeviceSet(cmd.Flags())
	},
}

var specCmd = &cobra.Command{
	Use:   "spec",
	Short: "Declarative spec files: their published schemas",
}

var specSchemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Print the JSON Schema of a spec file kind (CATALOG)",
	Long: `Prints the JSON Schema (draft 2020-12) of a spec file kind, as embedded in this CLI. It is
generated from the programmatic GraphQL schema and published at the URL its $id names, which a
YAML editor or a CI pipeline can point at. Only CATALOG has one.`,
	Run: func(cmd *cobra.Command, args []string) {
		kind := strings.ToUpper(strings.TrimSpace(specSchemaKind))
		if kind == "" {
			fail("--kind is required")
		}
		b, ok := catalog.Schema(rearm.DeclarativeKind(kind))
		if !ok {
			fail(fmt.Sprintf("no schema is published for kind %s; only CATALOG has one", kind))
		}
		_, _ = os.Stdout.Write(b)
	},
}

// enumFlag checks an enum flag against the values the client knows (its generated All<Enum> list), in
// any case, before anything is sent.
func enumFlag[T ~string](flag, value string, all []T) (T, error) {
	v := strings.ToUpper(strings.TrimSpace(value))
	names := make([]string, 0, len(all))
	for _, a := range all {
		if string(a) == v {
			return a, nil
		}
		names = append(names, string(a))
	}
	var zero T
	return zero, fmt.Errorf("%s must be one of %s", flag, strings.Join(names, ", "))
}

func anyChanged(flags *pflag.FlagSet, names ...string) bool {
	for _, n := range names {
		if flags.Changed(n) {
			return true
		}
	}
	return false
}

// The flags of medicaldevice set that make it send a medicalDevice block; --device-class alone does not.
var medicalDeviceBlockFlags = []string{"issuing-agency", "udi-bearing", "brand-name", "company-name", "gmdn-code",
	"end-of-support", "end-of-life", "clear-support-window", "fda-premarket", "sbom-recipe"}

// medicalDeviceRequest is what the flags of medicaldevice set ask, checked before anything is sent.
type medicalDeviceRequest struct {
	component   string
	typ         *rearm.ComponentType
	deviceClass *rearm.DeviceClass
	agency      *rearm.IssuingAgency
	fda         *rearm.PackageKindState
}

func readMedicalDeviceFlags(flags *pflag.FlagSet) (*medicalDeviceRequest, error) {
	r := &medicalDeviceRequest{component: strings.TrimSpace(mdsComponent)}
	if r.component == "" {
		return nil, errors.New("--component is required")
	}
	if flags.Changed("type") {
		t, err := enumFlag("--type", mdsType, []rearm.ComponentType{rearm.ComponentTypeComponent, rearm.ComponentTypeProduct})
		if err != nil {
			return nil, err
		}
		r.typ = &t
	}
	if flags.Changed("device-class") {
		dc, err := enumFlag("--device-class", mdsDeviceClass, rearm.AllDeviceClass)
		if err != nil {
			return nil, err
		}
		r.deviceClass = &dc
	}
	if flags.Changed("issuing-agency") {
		a, err := enumFlag("--issuing-agency", mdsIssuingAgency, rearm.AllIssuingAgency)
		if err != nil {
			return nil, err
		}
		r.agency = &a
	}
	if flags.Changed("fda-premarket") {
		s, err := enumFlag("--fda-premarket", mdsFdaPremarket, rearm.AllPackageKindState)
		if err != nil {
			return nil, err
		}
		r.fda = &s
	}
	return r, nil
}

// entry builds the one CATALOG entry medicaldevice set applies. exported is the entry as the export
// wrote it, or nil when the component does not exist (then r.typ is set). The profile is declared whole
// (design 3.2 rule 3), so every profile field the flags leave out is taken from the export; the window
// is sent only for the dates given (a date left out keeps the stored one); the exported FDA part is
// sent again, which the server finds as stored (rule C) unless a flag changes it.
func (r *medicalDeviceRequest) entry(flags *pflag.FlagSet, exported *rearm.CatalogComponentInput) *rearm.CatalogComponentInput {
	e := &rearm.CatalogComponentInput{Name: r.component, DeviceClass: r.deviceClass}
	if exported != nil {
		e.Name, e.Type = exported.Name, exported.Type
	} else {
		e.Type = *r.typ
	}
	if !anyChanged(flags, medicalDeviceBlockFlags...) {
		return e
	}
	md := &rearm.CatalogMedicalDeviceInput{}
	if exported != nil && exported.MedicalDevice != nil {
		stored := exported.MedicalDevice
		md.IssuingAgency, md.UdiBearing = stored.IssuingAgency, stored.UdiBearing
		if stored.GudidDefaults != nil {
			g := *stored.GudidDefaults
			md.GudidDefaults = &g
		}
		md.FdaPremarket, md.SbomRecipe = stored.FdaPremarket, stored.SbomRecipe
	}
	if r.agency != nil {
		md.IssuingAgency = r.agency
	}
	if flags.Changed("udi-bearing") {
		b := mdsUdiBearing
		md.UdiBearing = &b
	}
	gudid := func() *rearm.GudidDefaultsInput {
		if md.GudidDefaults == nil {
			md.GudidDefaults = &rearm.GudidDefaultsInput{}
		}
		return md.GudidDefaults
	}
	if flags.Changed("brand-name") {
		s := mdsBrandName
		gudid().BrandName = &s
	}
	if flags.Changed("company-name") {
		s := mdsCompanyName
		gudid().CompanyName = &s
	}
	if flags.Changed("gmdn-code") {
		s := mdsGmdnCode
		gudid().GmdnCode = &s
	}
	if anyChanged(flags, "end-of-support", "end-of-life") {
		w := &rearm.CatalogDeviceSupportWindowInput{}
		if flags.Changed("end-of-support") {
			s := mdsEndOfSupport
			w.Eos = &s
		}
		if flags.Changed("end-of-life") {
			s := mdsEndOfLife
			w.Eol = &s
		}
		md.DeviceSupportWindow = w
	}
	if flags.Changed("clear-support-window") {
		b := mdsClearWindow
		md.ClearDeviceSupportWindow = &b
	}
	if r.fda != nil {
		md.FdaPremarket = r.fda
	}
	if flags.Changed("sbom-recipe") {
		s := mdsSbomRecipe
		md.SbomRecipe = &s
	}
	e.MedicalDevice = md
	return e
}

// exportedEntry reads one component's entry from the CATALOG export; nil when there is none.
func exportedEntry(ctx context.Context, c *rearm.Client, name string) (*rearm.CatalogComponentInput, error) {
	f, err := catalog.ExportCatalog(ctx, c, []string{name})
	if err != nil {
		if catalog.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, e := range f.Components {
		if e != nil && strings.EqualFold(e.Name, name) {
			return e, nil
		}
	}
	return nil, nil
}

func runMedicalDeviceSet(flags *pflag.FlagSet) {
	r, err := readMedicalDeviceFlags(flags)
	if err != nil {
		fail(err.Error())
	}
	ctx := context.Background()
	exported, err := exportedEntry(ctx, rearmClient(), r.component)
	if err != nil {
		fail(describeError(err))
	}
	if exported == nil && r.typ == nil {
		fail(fmt.Sprintf("component %s not found; pass --type COMPONENT or PRODUCT to create it", r.component))
	}
	authoritative := false
	f := &catalog.CatalogFile{CatalogSpecInput: rearm.CatalogSpecInput{
		Kind:          rearm.DeclarativeKindCatalog,
		Version:       1,
		Authoritative: &authoritative,
		Components:    []*rearm.CatalogComponentInput{r.entry(flags, exported)},
	}}
	res, err := catalog.Apply(ctx, rearmClient(), f, mdsDryRun, nil)
	if err != nil {
		fail(describeError(err))
	}
	fmt.Print(catalog.Format(res))
	if res.Errors > 0 {
		os.Exit(1)
	}
}

// createComponentMedical adds deviceClass and medicalProfile to a createcomponent body from the medical
// flags (design 3.5, G1), checking them before anything is sent. Without a medical flag the body is
// left exactly as it was.
func createComponentMedical(body map[string]interface{}, flags *pflag.FlagSet) error {
	profileGiven := anyChanged(flags, "issuing-agency", "udi-bearing", "brand-name", "company-name", "gmdn-code")
	classGiven := flags.Changed("device-class")
	if !classGiven && !profileGiven {
		return nil
	}
	var dc rearm.DeviceClass
	if classGiven {
		v, err := enumFlag("--device-class", ccDeviceClass, rearm.AllDeviceClass)
		if err != nil {
			return err
		}
		dc = v
	}
	var agency rearm.IssuingAgency
	if flags.Changed("issuing-agency") {
		v, err := enumFlag("--issuing-agency", ccIssuingAgency, rearm.AllIssuingAgency)
		if err != nil {
			return err
		}
		agency = v
	}
	if profileGiven && dc != rearm.DeviceClassMedicalUntracked && dc != rearm.DeviceClassMedicalTracked {
		return errors.New("the medical flags need --device-class MEDICAL_UNTRACKED or MEDICAL_TRACKED")
	}
	if classGiven {
		body["deviceClass"] = string(dc)
	}
	if !profileGiven {
		return nil
	}
	profile := map[string]interface{}{}
	if agency != "" {
		profile["issuingAgency"] = string(agency)
	}
	if flags.Changed("udi-bearing") {
		profile["udiBearing"] = ccUdiBearing
	}
	gudid := map[string]interface{}{}
	if flags.Changed("brand-name") {
		gudid["brandName"] = ccBrandName
	}
	if flags.Changed("company-name") {
		gudid["companyName"] = ccCompanyName
	}
	if flags.Changed("gmdn-code") {
		gudid["gmdnCode"] = ccGmdnCode
	}
	if len(gudid) > 0 {
		profile["gudidDefaults"] = gudid
	}
	body["medicalProfile"] = profile
	return nil
}

// gudidRecordInput decodes addrelease --gudid-record strictly (design 3.5): into the GudidRecordInput
// fields, refusing an unknown key, a wrong type or anything after the object, and returns the record as
// the JSON object it was, so the request carries the keys given and no others.
func gudidRecordInput(s string) (map[string]interface{}, error) {
	var typed rearm.GudidRecordInput
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&typed); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}
	var record map[string]interface{}
	if err := json.Unmarshal([]byte(s), &record); err != nil {
		return nil, err
	}
	return record, nil
}

func init() {
	catalogApplyCmd.Flags().StringVarP(&specFile, "file", "f", "", "the CATALOG file (YAML or JSON)")
	catalogApplyCmd.Flags().BoolVar(&specDryRun, "dry-run", false, "show the change set without applying it")
	catalogApplyCmd.Flags().BoolVar(&specNoSource, "no-source", false, "do not record the file's repository, commit and path")
	catalogExportCmd.Flags().StringSliceVar(&catalogComponentNames, "component", nil, "a component or product name; repeat for several (the file is then not authoritative)")
	catalogExportCmd.Flags().StringVarP(&specOut, "output", "o", "", "write to this file instead of stdout")
	catalogCmd.AddCommand(catalogApplyCmd, catalogExportCmd)

	f := medicalDeviceSetCmd.Flags()
	f.StringVar(&mdsComponent, "component", "", "the component or product, by name (required)")
	f.StringVar(&mdsType, "type", "", "COMPONENT or PRODUCT: create the component when it does not exist")
	f.StringVar(&mdsDeviceClass, "device-class", "", "NONE, MEDICAL_UNTRACKED or MEDICAL_TRACKED")
	f.StringVar(&mdsIssuingAgency, "issuing-agency", "", "the UDI issuing agency: GS1, HIBCC or ICCBBA")
	f.BoolVar(&mdsUdiBearing, "udi-bearing", false, "whether releases carry a UDI (--udi-bearing=true|false)")
	f.StringVar(&mdsBrandName, "brand-name", "", "GUDID default brand name")
	f.StringVar(&mdsCompanyName, "company-name", "", "GUDID default company name")
	f.StringVar(&mdsGmdnCode, "gmdn-code", "", "GUDID default GMDN code")
	f.StringVar(&mdsEndOfSupport, "end-of-support", "", "end of support (last security update), YYYY-MM-DD")
	f.StringVar(&mdsEndOfLife, "end-of-life", "", "end of life (last sale date), YYYY-MM-DD")
	f.BoolVar(&mdsClearWindow, "clear-support-window", false, "retract the stored device support window")
	f.StringVar(&mdsFdaPremarket, "fda-premarket", "", "ReARM Pro, products only: ENABLED or DISABLED")
	f.StringVar(&mdsSbomRecipe, "sbom-recipe", "", "ReARM Pro, products only: the SBOM recipe (an SBOM profile name) of the FDA package")
	f.BoolVar(&mdsDryRun, "dry-run", false, "show the change without applying it")
	medicalDeviceCmd.AddCommand(medicalDeviceSetCmd)

	specSchemaCmd.Flags().StringVar(&specSchemaKind, "kind", "", "the spec file kind: CATALOG")
	specCmd.AddCommand(specSchemaCmd)

	cc := createComponentCmd.PersistentFlags()
	cc.StringVar(&ccDeviceClass, "device-class", "", "(Optional) NONE, MEDICAL_UNTRACKED or MEDICAL_TRACKED")
	cc.StringVar(&ccIssuingAgency, "issuing-agency", "", "(Optional) the UDI issuing agency: GS1, HIBCC or ICCBBA; needs --device-class MEDICAL_UNTRACKED or MEDICAL_TRACKED")
	cc.BoolVar(&ccUdiBearing, "udi-bearing", false, "(Optional) whether releases carry a UDI (--udi-bearing=true|false); needs a medical --device-class")
	cc.StringVar(&ccBrandName, "brand-name", "", "(Optional) GUDID default brand name; needs a medical --device-class")
	cc.StringVar(&ccCompanyName, "company-name", "", "(Optional) GUDID default company name; needs a medical --device-class")
	cc.StringVar(&ccGmdnCode, "gmdn-code", "", "(Optional) GUDID default GMDN code; needs a medical --device-class")

	rootCmd.AddCommand(catalogCmd, medicalDeviceCmd, specCmd)
}
