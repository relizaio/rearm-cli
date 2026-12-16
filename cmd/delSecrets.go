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
	"fmt"
	"os"
	"regexp"
	"strings"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

var deliverableDigest string

func init() {
	deliverableGetSecrets.PersistentFlags().StringVar(&instance, "instance", "", "UUID of instance for which to generate (either this, or instanceuri must be provided)")
	deliverableGetSecrets.PersistentFlags().StringVar(&instanceURI, "instanceuri", "", "URI of instance for which to generate (either this, or instanceuri must be provided)")
	deliverableGetSecrets.PersistentFlags().StringVar(&deliverableDigest, "deldigest", "", "Digest or hash of the deliverable to resolve secrets for")
	deliverableGetSecrets.PersistentFlags().StringVar(&namespace, "namespace", "", "Namespace to use for secrets (optional, defaults to default namespace)")
	deliverableGetSecrets.MarkPersistentFlagRequired("deldigest")

	devopsCmd.AddCommand(deliverableGetSecrets)

	isInstHasSecretCertCmd.PersistentFlags().StringVar(&instance, "instance", "", "UUID of instance for which to check (optional)")
	isInstHasSecretCertCmd.PersistentFlags().StringVar(&instanceURI, "instanceuri", "", "URI of instance for which to check (optional)")
	devopsCmd.AddCommand(isInstHasSecretCertCmd)
}

var deliverableGetSecrets = &cobra.Command{
	Use:   "delsecrets",
	Short: "Get secrets to download specific deliverable",
	Long: `Command to get secrets for specific deliverable. Deliverable must belong to the organization.
			Secret names are returned`,
	Run: func(cmd *cobra.Command, args []string) {
		if len(instance) <= 0 && len(instanceURI) <= 0 && !strings.HasPrefix(apiKeyId, "INSTANCE__") && !strings.HasPrefix(apiKeyId, "CLUSTER__") {
			fmt.Println("instance or instanceURI not specified!")
			os.Exit(1)
		}

		if len(namespace) <= 1 {
			namespace = "default"
		}

		variables := map[string]interface{}{
			"instanceUuid":      instance,
			"instanceUri":       instanceURI,
			"deliverableDigest": deliverableDigest,
			"namespace":         namespace,
		}

		data, err := sendGraphQLRequest(rearm.DeliverableDownloadSecrets_Operation, variables)
		if err != nil && hubLacksRegistryHost(err) {
			// A server that does not know the field: ask once more without it, print what it
			// answers as before, and say on stderr that the registry host is missing.
			data, err = sendGraphQLRequest(rearm.DeliverableDownloadSecretsWithoutHost_Operation, variables)
			if err != nil {
				printGqlError(err)
				os.Exit(1)
			}
			printDeliverableAuthWithoutHost(data)
			fmt.Fprintln(os.Stderr, delSecretsWithoutHostNote)
			return
		}
		if err != nil {
			printGqlError(err)
			os.Exit(1)
		}

		var hostRespData DeliverableAuthHostResp
		secretData, _ := data["deliverableDownloadSecrets"].(map[string]interface{})
		host, ok := registryHostOf(secretData)
		if !ok {
			// Nothing of the answer is printed: a caller that logs a failed run logs no secret.
			fmt.Fprintln(os.Stderr, delSecretsBadHostError)
			os.Exit(1)
		}
		if secretData != nil {
			hostRespData.Responsewrapper.Login, _ = secretData["login"].(string)
			hostRespData.Responsewrapper.Password, _ = secretData["password"].(string)
			hostRespData.Responsewrapper.Type, _ = secretData["type"].(string)
		}
		hostRespData.Responsewrapper.RegistryHost = host

		respJson, err := json.Marshal(hostRespData)
		if err != nil {
			panic(err)
		}

		fmt.Print(string(respJson))
	},
}

// printDeliverableAuthWithoutHost prints the three keys of a server without the field
// registryHost, the output of the CLI before the field: login, password and type, no line end.
func printDeliverableAuthWithoutHost(data map[string]interface{}) {
	var respData DeliverableAuthResp
	if secretData, ok := data["deliverableDownloadSecrets"].(map[string]interface{}); ok {
		respData.Responsewrapper.Login, _ = secretData["login"].(string)
		respData.Responsewrapper.Password, _ = secretData["password"].(string)
		respData.Responsewrapper.Type, _ = secretData["type"].(string)
	}

	respJson, err := json.Marshal(respData)
	if err != nil {
		panic(err)
	}

	fmt.Print(string(respJson))
}

// The note written on stderr when the server does not know the field registryHost and the
// secrets were asked for again without it.
const delSecretsWithoutHostNote = "Note: this ReARM server does not know the field registryHost; the download secrets are printed without a registry host."

// The error written on stderr when the server answers a registryHost that is not of the form; the
// value is not repeated and nothing of the answer is printed.
const delSecretsBadHostError = "Error: the server answered a registryHost that is not a lower-case host name with an optional port; the download secrets are not printed."

// registryHostForm is the form of registryHost: a lower-case host name with an optional port. The
// form is fixed by the server's contract for this field; when the server's form is widened, this
// expression is widened in a CLI release that agents run before the server's change.
var registryHostForm = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?$`)

// registryHostMaxBytes is the longest registryHost the server answers.
const registryHostMaxBytes = 259

// isRegistryHostForm reports whether host is a registryHost of the form, as a whole text, at most
// registryHostMaxBytes bytes long. Nothing is trimmed, lower-cased or cut.
func isRegistryHostForm(host string) bool {
	return len(host) <= registryHostMaxBytes && registryHostForm.MatchString(host)
}

// registryHostOf reads registryHost from the answer's object: nil when the object is null, the key
// is missing or its value is null; the text when it is of the form. ok is false for anything else.
func registryHostOf(secretData map[string]interface{}) (host *string, ok bool) {
	value, present := secretData["registryHost"]
	if !present || value == nil {
		return nil, true
	}
	text, isText := value.(string)
	if !isText || !isRegistryHostForm(text) {
		return nil, false
	}
	return &text, true
}

// hubLacksRegistryHost reports whether err is the server's own statement that it does not have
// the field registryHost: GraphQL errors, at least one, and every entry's message names both
// FieldUndefined and registryHost. Nothing else asks for the secrets again without the field.
func hubLacksRegistryHost(err error) bool {
	var gqlErrs rearm.GraphQLErrors
	if !errors.As(err, &gqlErrs) || len(gqlErrs) == 0 {
		return false
	}
	for _, e := range gqlErrs {
		if !strings.Contains(e.Message, "FieldUndefined") || !strings.Contains(e.Message, "registryHost") {
			return false
		}
	}
	return true
}

var isInstHasSecretCertCmd = &cobra.Command{
	Use:   "iscertinit",
	Short: "Use to check whether instance has sealed cert property configured",
	Long: `Bitnami Sealed Certificate property is used to encrypt secrets for instance.
	This command checks whether this property is configured for the particular instance.`,
	Run: func(cmd *cobra.Command, args []string) {
		query := rearm.IsInstanceHasSealedSecretCert_Operation
		variables := map[string]interface{}{
			"instanceUuid": instance,
			"instanceUri":  instanceURI,
		}

		data, err := sendGraphQLRequest(query, variables)
		if err != nil {
			printGqlError(err)
			os.Exit(1)
		}

		var respData IsHasCertRHResp
		if val, ok := data["isInstanceHasSealedSecretCert"].(bool); ok {
			respData.Responsewrapper = val
		}

		jsonResp, _ := json.Marshal(respData.Responsewrapper)
		fmt.Println(string(jsonResp))
	},
}

type DeliverableAuthResp struct {
	Responsewrapper DeliverableAuthRespMaps `json:"deliverableDownloadSecrets"`
}

type DeliverableAuthRespMaps struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	Type     string `json:"type"`
}

// DeliverableAuthHostResp is the output when the server was asked for registryHost: the key is
// always present, a text of the form or null.
type DeliverableAuthHostResp struct {
	Responsewrapper DeliverableAuthHostRespMaps `json:"deliverableDownloadSecrets"`
}

type DeliverableAuthHostRespMaps struct {
	Login        string  `json:"login"`
	Password     string  `json:"password"`
	Type         string  `json:"type"`
	RegistryHost *string `json:"registryHost"`
}
