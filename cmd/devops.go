/*
The MIT License (MIT)

Copyright (c) 2020 - 2025 Reliza Incorporated (Reliza (tm), https://reliza.io)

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
	"fmt"
	"os"
	"strconv"
	"strings"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

var sealedCert string

var devopsCmd = &cobra.Command{
	Use:   "devops",
	Short: "DevOps commands",
	Long:  `Set of commands for DevOps operations.`,
}

var exportInstCmd = &cobra.Command{
	Use:   "exportinst",
	Short: "Outputs the Cyclone DX spec of your instance",
	Long:  `Outputs the Cyclone DX spec of your instance`,
	Run: func(cmd *cobra.Command, args []string) {
		cycloneBytes := getInstanceRevisionCycloneDxExportV1(apiKeyId, instance, revision, instanceURI, namespace, stateType)
		fmt.Println(string(cycloneBytes))
	},
}

func init() {
	exportInstCmd.PersistentFlags().StringVar(&instance, "instance", "", "UUID of instance for which export from (optional)")
	exportInstCmd.PersistentFlags().StringVar(&instanceURI, "instanceuri", "", "URI of instance for which to export from (optional)")
	exportInstCmd.PersistentFlags().StringVar(&revision, "revision", "", "Revision of instance for which to export from (optional, default is -1 meaning current approved state)")
	exportInstCmd.PersistentFlags().StringVar(&stateType, "statetype", "", "Instance state type: PLAN (approved/expected) or ACTUAL (currently deployed). Overrides revision-based state selection when set (optional)")
	exportInstCmd.PersistentFlags().StringVar(&namespace, "namespace", "", "Use to define specific namespace for instance export (optional)")

	setInstSecretCertCmd.PersistentFlags().StringVar(&sealedCert, "cert", "", "Sealed certificate used by the instance (required)")

	devopsCmd.AddCommand(exportInstCmd)
	devopsCmd.AddCommand(setInstSecretCertCmd)
	rootCmd.AddCommand(devopsCmd)
}

var setInstSecretCertCmd = &cobra.Command{
	Use:   "setsecretcert",
	Short: "Use to to set sealed cert property on the instance",
	Long: `Bitnami Sealed Certificate property is used to encrypt secrets for instance.
	This command sets this certificate for the particular instance.
	Only supports instance own API Key.

	ReARM stores the first certificate and refuses a different one; a user replaces it on the instance page.

	When ReARM answers true (it holds exactly this certificate), the command prints true and ends with status 0.
	When ReARM answers false or no boolean (an older ReARM that refused or failed), the command prints false,
	writes on standard error that ReARM did not store the certificate, and ends with status 1.
	When ReARM answers an error (a newer ReARM refuses a different certificate this way), the command prints
	nothing on standard output, writes Error: and the messages on standard error, and ends with status 1.`,
	Run: func(cmd *cobra.Command, args []string) {
		query := rearm.SetInstanceSealedSecretCert_Operation
		variables := map[string]interface{}{"sealedCert": sealedCert}

		data, err := sendGraphQLRequest(query, variables)
		stdout, stderr, status := setSecretCertOutcome(data, err)
		if stdout != "" {
			fmt.Println(stdout)
		}
		if stderr != "" {
			fmt.Fprintln(os.Stderr, stderr)
		}
		if status != 0 {
			os.Exit(status)
		}
	},
}

// setSecretCertNotStored is what devops setsecretcert writes on standard error when ReARM did not answer true.
const setSecretCertNotStored = "Error: ReARM did not store the certificate (its answer was false). " +
	"A different certificate may be stored for this instance. A user who may change the instance replaces " +
	"or removes the property SEALED_SECRETS_CERT on the page of the instance."

// setSecretCertOutcome decides what devops setsecretcert prints and how it ends, from the answer of
// setInstanceSealedSecretCert: only the boolean true is success. A false, a null, a missing member or
// any other value means the certificate was not stored; an error (a refusal of a newer ReARM, or a
// transport failure) goes to standard error, for this command only.
func setSecretCertOutcome(data map[string]interface{}, err error) (stdout string, stderr string, status int) {
	if err != nil {
		return "", "Error: " + describeError(err), 1
	}
	if stored, ok := data["setInstanceSealedSecretCert"].(bool); ok && stored {
		return "true", "", 0
	}
	return "false", setSecretCertNotStored, 1
}

func getInstanceRevisionCycloneDxExportV1(apiKeyId string, instance string, revision string, instanceURI string, namespace string, stateType string) []byte {
	if len(instance) <= 0 && len(instanceURI) <= 0 && !strings.HasPrefix(apiKeyId, "INSTANCE__") && !strings.HasPrefix(apiKeyId, "CLUSTER__") {
		fmt.Println("instance or instanceURI not specified!")
		os.Exit(1)
	}

	if len(revision) < 1 {
		revision = "-1"
	}

	if len(namespace) <= 0 {
		namespace = ""
	}

	if len(stateType) == 0 {
		stateType = "PLAN"
	}

	query := rearm.GetInstanceRevisionCycloneDxExportProg_Operation
	intRevision, _ := strconv.Atoi(revision)
	variables := map[string]interface{}{
		"instanceUuid": instance,
		"instanceUri":  instanceURI,
		"revision":     intRevision,
		"namespace":    namespace,
		"stateType":    stateType,
	}

	data, err := sendGraphQLRequest(query, variables)
	if err != nil {
		printGqlError(err)
		os.Exit(1)
	}

	if result, ok := data["getInstanceRevisionCycloneDxExportProg"].(string); ok {
		return []byte(result)
	}
	return []byte("")
}
