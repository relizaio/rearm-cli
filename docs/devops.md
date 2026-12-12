# DevOps Commands

Base Command: `devops`

## Table of Contents

1. [Export Instance CycloneDX BOM](#151-export-instance-cyclonedx-bom)
2. [Set Sealed Secret Certificate on Instance](#152-set-sealed-secret-certificate-on-instance)
3. [Replace Tags on Deployment Templates for GitOps](#153-replace-tags-on-deployment-templates-for-gitops)
   - [Using Instance and Revision](#using-instance-and-revision)
   - [Using Product and Version](#using-product-and-version)
   - [Using Environment](#using-environment)
4. [Retrieve Instance Properties and Secrets](#154-retrieve-instance-properties-and-secrets)
5. [Override and Get Merged Helm Chart Values](#155-override-and-get-merged-helm-chart-values)
6. [Get Deliverable Download Secrets](#156-get-deliverable-download-secrets)
7. [Check if Instance Has Sealed Secret Certificate](#157-check-if-instance-has-sealed-secret-certificate)
8. [Send Deployment Metadata From Instance](#158-send-deployment-metadata-from-instance)
9. [List Product Feature Sets on an Instance Plan](#159-list-product-feature-sets-on-an-instance-plan)
10. [Switch Product Feature Set on an Instance](#1510-switch-product-feature-set-on-an-instance)
11. [Version Feature Set on a Product](#1511-version-feature-set-on-a-product)
12. [Report Deployment Failures From a CD Agent](#1512-report-deployment-failures-from-a-cd-agent)
13. [Check the Images of a Rendered Chart](#1513-check-the-images-of-a-rendered-chart)

---

## 15.1 Export Instance CycloneDX BOM

The `devops exportinst` command outputs the CycloneDX specification of your instance. It queries ReARM for the instance revision and returns the full CycloneDX BOM in JSON format.

The **--statetype** flag controls which state of the instance is exported:
- Default value is *PLAN* - outputs all product and component releases that are *approved* (expected) for the instance.
- Set to *ACTUAL* to output component releases *currently deployed* on the instance.

The **--revision** flag selects a specific historical revision and can be combined with `--statetype`:
- Default value is *-1*, which means the current state (latest approved or latest deployed, depending on `--statetype`).
- Set to a specific revision number obtained from ReARM to retrieve data for that exact revision.


Sample command using instance UUID:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops exportinst \
    -i instance_api_id \
    -k instance_api_key \
    --instance "instance-uuid"
```

Sample command using instance URI:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops exportinst \
    -i instance_api_id \
    -k instance_api_key \
    --instanceuri "instance-uri"
```

Sample command for ACTUAL (currently deployed) state:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops exportinst \
    -i instance_api_id \
    -k instance_api_key \
    --instance "instance-uuid" \
    --statetype ACTUAL
```

Sample command with specific revision and namespace:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops exportinst \
    -i instance_api_id \
    -k instance_api_key \
    --instance "instance-uuid" \
    --revision 3 \
    --statetype PLAN \
    --namespace "production"
```

Note: authentication can also be performed using instance-level or cluster-level API keys (prefixed with `INSTANCE__` or `CLUSTER__`), in which case `--instance` and `--instanceuri` flags are optional.

Sample command with instance-level API key:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops exportinst \
    -i INSTANCE__instance-api-id \
    -k instance-api-key
```

**Flags:**
- **--instance** - Instance UUID (required unless instanceuri is provided or an instance/cluster API key is used)
- **--instanceuri** - Instance URI, alternative to instance UUID (optional)
- **--revision** - Instance revision number (optional, default is -1 meaning current state)
- **--statetype** - Instance state type: `PLAN` (approved/expected, default) or `ACTUAL` (currently deployed). Can be combined with `--revision` (optional)
- **--namespace** - Namespace within the instance (optional)

**Output:**

On success, the command outputs the full CycloneDX JSON BOM for the instance revision:

```json
{
  "bomFormat": "CycloneDX",
  "specVersion": "1.6",
  "version": 1,
  "metadata": { ... },
  "components": [ ... ]
}
```

On failure, an error message is displayed.

## 15.2 Set Sealed Secret Certificate on Instance

The `devops setsecretcert` command sets the Bitnami Sealed Certificate property on an instance. This certificate is used to encrypt secrets for the instance. Only supports instance's own API Key.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops setsecretcert \
    -i instance_api_id \
    -k instance_api_key \
    --cert "sealed-certificate-value"
```

**Flags:**
- **--cert** - Sealed certificate used by the instance (required)

ReARM stores the first certificate and refuses a different one; a user replaces it on the instance page (the property `SEALED_SECRETS_CERT`).

**Output:**

- ReARM answers `true` (it holds exactly this certificate, stored now or before): the command prints `true` on standard output, nothing on standard error, and ends with status 0.
- ReARM answers `false`, `null` or no answer at all (an older ReARM that refused or failed): the command prints `false` on standard output, writes `Error: ReARM did not store the certificate (its answer was false). A different certificate may be stored for this instance. A user who may change the instance replaces or removes the property SEALED_SECRETS_CERT on the page of the instance.` on standard error, and ends with status 1.
- ReARM answers an error (a newer ReARM refuses a different certificate this way), or ReARM cannot be reached: the command prints nothing on standard output, writes `Error: ` and the messages on standard error, and ends with status 1.

Only status 0 with `true` means ReARM holds the certificate.

## 15.3 Replace Tags on Deployment Templates for GitOps

The `devops replacetags` command replaces image tags in deployment templates (Helm values, Docker Compose, k8s manifests) with correct artifact versions. Tags can be sourced from an instance revision, an exact product version, the latest product release approved for an environment, or a local CycloneDX/text file.

### Using Instance and Revision

```bash
docker run --rm \
    -v /local/path/to/values.yaml:/values.yaml \
    -v /local/path/to/output_dir:/output_dir \
    registry.relizahub.com/library/rearm-cli \
    devops replacetags \
    -i api_id \
    -k api_key \
    --instanceuri <instance_uri> \
    --revision <revision_number> \
    --infile /values.yaml \
    --outfile /output_dir/output_values.yaml
```

### Using Product and Version

```bash
docker run --rm \
    -v /local/path/to/values.yaml:/values.yaml \
    -v /local/path/to/output_dir:/output_dir \
    registry.relizahub.com/library/rearm-cli \
    devops replacetags \
    -i api_id \
    -k api_key \
    --product <product_uuid_or_name> \
    --version <product_version> \
    --infile /values.yaml \
    --outfile /output_dir/output_values.yaml
```

### Using Product and Environment

Uses the latest release of the product (on its base Feature Set) that is approved for the environment. Environment approvals are add-only: a later disapproval does not revoke them.

```bash
docker run --rm \
    -v /local/path/to/values.yaml:/values.yaml \
    -v /local/path/to/output_dir:/output_dir \
    registry.relizahub.com/library/rearm-cli \
    devops replacetags \
    -i api_id \
    -k api_key \
    --product <product_uuid_or_name> \
    --env PRODUCTION \
    --infile /values.yaml \
    --outfile /output_dir/output_values.yaml
```

**Flags:**
- **--infile** - Input file to parse, such as helm values file or docker compose file
- **--outfile** - Output file with parsed values (optional, if not supplied - outputs to stdout)
- **--indirectory** - Path to directory of input files to parse (either infile or indirectory is required)
- **--outdirectory** - Path to directory of output files (required if indirectory is used)
- **--tagsource** - Source file with tags (optional, specify either source file, instance, or product)
- **--env** - With `--product`: use the latest product release approved for this environment, one of DEV, BUILD, TEST, SIT, UAT, PAT, STAGING, PRODUCTION (optional)
- **--instance** - Instance UUID for which to generate tags (optional)
- **--instanceuri** - Instance URI for which to generate tags (optional)
- **--revision** - Instance revision for which to generate tags (optional, default is -1 meaning current state)
- **--statetype** - Instance state type: `PLAN` (approved/expected, default) or `ACTUAL` (currently deployed). Can be combined with `--revision` (optional)
- **--namespace** - Specific namespace for replace tagging (optional)
- **--product** - UUID of the product, or its name when it is unique among the org's active components and products (case-insensitive; unknown or ambiguous names error); needs `--version` or `--env` (optional)
- **--version** - Exact product version for which to generate tags (optional; with `--product`, either this or `--env`)
- **--defsource** - Source file for definitions, e.g. output of helm template command (optional). It narrows the replacements to the images found in that file; it does not check them.
- **--type** - Type of source tags file: cyclonedx (default) or text
- **--provenance** - Enable/disable adding provenance metadata to beginning of outfile (optional, default true)
- **--parsemode** - Parse mode: extended (default), simple (only image tags), or strict: the run fails when a line with the key `image:` names an image the tag source does not list, when an `image:` block does, and when an `image:` block is written in a form strict does not read. Strict reads a block that has one plain `key: value` line per key and one `repository:` line (with or without a `registry:` line) holding a plain image name, or only pull settings; it fails on any other block, also when the image is listed. Strict reads the input file only, stops at the first failure, does not look at keys of other names or at list items (`- image:`), and says that an image is listed, not that it is pinned by a digest.
- **--fordiff** - Resolve secrets by timestamp instead of sealed value; disables provenance (optional, default false)
- **--resolveprops** - Resolve instance properties and secrets from ReARM (optional, default false)
- **--usenamespaceproduct** - Use namespace and product for prop resolution (optional, default false)

**Property and Secret Resolution:**

To resolve secrets and properties from instances, set `--resolveprops` to true. In the templated file, properties are defined as `$RELIZA{PROPERTY.property_key}` (with optional default: `$RELIZA{PROPERTY.property_key:default_value}`), and secrets as `$RELIZA{SECRET.secret_key}` or `$RELIZA{PLAINSECRET.secret_key}`.

**Values layouts:**

For a Helm values file, replacetags looks for images it knows from ReARM in these layouts:

| Layout | What is written |
|---|---|
| One value: `image: name:tag`, or (extended mode) any key whose value ends with the image name | The whole reference, `registry/name:tag@digest`, in place of the value |
| A block `image:` with `registry:`, `repository:`, `tag:` and `digest:` (or `sha:`) | Registry and repository as ReARM has them, the tag, and the digest in `digest:` (its hex part in `sha:`) |
| A block `image:` with `registry:`, `repository:` and `tag:` | Registry and repository as ReARM has them, and `tag: tag@digest` (the digest alone when ReARM has no tag) |
| A block `image:` with `repository:` and `tag:` and no `registry:` (what `helm create` writes) | `repository:` is kept; `tag: "tag@digest"`. With a `digest:` or `sha:` line in the block: `tag: "tag"` and the digest on that line |

The last layout is matched by image name: the repository in the values file and the image in ReARM must be the same name (`nginx`, `library/nginx` and `docker.io/library/nginx` are one name; `team/app` and `registry.example.com/team/app` are not). An image ReARM does not know is left as it is.

Not understood as a block, and handled line by line (the whole reference is written on a line that ends with the image name):

- a block with `repository:` and no `tag:` line. This is right for a template that uses the repository value alone as the whole image; such a block must not have a `tag:` line;
- a repository value that already holds a tag or a digest, a template (`{{ ... }}`) or a `$RELIZA{...}` text;
- a registry kept under another key (for example `global.registry`);
- an empty line or a nested map between `image:` and its `tag:` line: keep `repository:` and `tag:` directly under `image:`, before any nested key;
- `image: {repository: ..., tag: ...}` on one line, a block under a key other than `image:`, and a block whose `image:` line carries a comment or a value.

**A template that uses the repository value alone.** Some charts write `image: {{ .Values.image.repository }}` and do not use `image.tag`. The `image:` block of such a chart must not have a `tag:` line. When all three are true (the template does not use the tag; the block has a `tag:` line; the `repository:` value is a plain name with no tag or digest in it), replacetags writes tag and digest to the `tag:` line, the template does not read it, and the chart renders the image name alone, without tag and without digest: the cluster pulls `latest`, or the pull fails. replacetags does not report this in any parse mode: it reads the values file, not the template. To fix the chart, delete the unused `tag:` line (the whole reference is then written on the `repository:` line), or use the tag in the template. `devops checkimages` (15.13) refuses such a render with `NO_DIGEST_IN_REFERENCE`. CLI versions older than this layout wrote the whole reference on the `repository:` line of such a block too; before you move a CD agent from one of them, search the charts it deploys for templates that use `image.repository` without `image.tag`.

## 15.4 Retrieve Instance Properties and Secrets

The `devops instprops` command retrieves specific properties and secrets for an instance from ReARM. Secrets are only returned if allowed to be read by the instance, if the instance has a sealed certificate set, and in encrypted form.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops instprops \
    -i instance_api_id \
    -k instance_api_key \
    --instance "instance-uuid" \
    --property "FQDN" \
    --secret "DB_PASSWORD"
```

**Flags:**
- **--instanceuri** - URI of the instance (optional, either instanceuri or instance flag or instance API key must be used).
- **--revision** - Revision number for the instance to use as a source for properties (optional, defaults to -1 which represents latest).
- **--namespace** - Specific namespace of the instance to use to retrieve sealed secrets - as secrets are returned sealed with namespace scope (optional, default to "default").
- **--product** - UUID or name of specific product (optional)
- **--usenamespaceproduct** - Use namespace and product for prop resolution (optional, default false)
- **--property** - Specifies name of the property to retrieve. For multiple properties, use multiple --property flags.
- **--secret** - Specifies name of the secret to retrieve. For multiple secrets, use multiple --secret flags.

## 15.5 Override and Get Merged Helm Chart Values

The `devops helmvalues` command lets you do a helm style override of the default helm chart values and outputs merged helm values.

Sample command:

```bash
docker run --rm \
    -v /local/path/to/chart:/chart \
    registry.relizahub.com/library/rearm-cli \
    devops helmvalues /chart \
    -f values-override-1.yaml \
    -f values-override-2.yaml \
    -o /chart/output-values.yaml
```

**Flags:**
- **--outfile | -o** - Output file with merged values (optional, if not supplied - outputs to stdout).
- **--values | -f** - Specify override values YAML file. Indicate file name only here, path would be resolved according to path to the chart in the command. Can specify multiple value files - in that case and if different values files define same properties, properties in the files that appear later in the command will take precedence - just like helm works.

## 15.6 Get Deliverable Download Secrets

The `devops delsecrets` command retrieves secrets needed to download a specific deliverable. The deliverable must belong to the organization.

Sample command:

```bash
docker run --rm \
    registry.relizahub.com/library/rearm-cli \
    devops delsecrets \
    -i api_id \
    -k api_key \
    --instance "instance-uuid" \
    --deldigest "sha256:abc123..."
```

**Flags:**
- **--instance** - UUID of instance for which to generate (either this, or instanceuri must be provided).
- **--instanceuri** - URI of instance for which to generate (either this, or instanceuri must be provided).
- **--deldigest** - Digest or hash of the deliverable to resolve secrets for (required).
- **--namespace** - Namespace to use for secrets (optional, defaults to default namespace).

**Output:** one JSON object on stdout, `{"deliverableDownloadSecrets":{"login":"...","password":"...","type":"CREDS","registryHost":"registry.example.com:8443"}}`.

- **login**, **password** - sealed for the cluster of the instance; empty when the deliverable needs no credentials.
- **type** - `NOCREDS`, `CREDS` or `ECR`.
- **registryHost** - the host, with the port when the deliverable's address names one, in lower case, of the registry these credentials belong to; `null` when the server names none. Compare it with the host you are about to log in to before you send the credentials anywhere. The key is absent when the server is older and does not know the field; the command then prints a note on stderr and the three other keys as before.

## 15.7 Check if Instance Has Sealed Secret Certificate

The `devops iscertinit` command checks whether an instance has a Bitnami Sealed Certificate property configured. This property is used to encrypt secrets for the instance.

Sample command:

```bash
docker run --rm \
    registry.relizahub.com/library/rearm-cli \
    devops iscertinit \
    -i api_id \
    -k api_key \
    --instance "instance-uuid"
```

**Flags:**
- **--instance** - UUID of instance for which to check (optional, either this or instanceuri must be provided).
- **--instanceuri** - URI of instance for which to check (optional, either this or instance must be provided).

## 15.8 Send Deployment Metadata From Instance

The `devops instdata` command sends digests of active deployments from an instance to ReARM. The API key must be generated for the instance from ReARM.

Sample command:

```bash
docker run --rm \
    registry.relizahub.com/library/rearm-cli \
    devops instdata \
    -i instance_api_id \
    -k instance_api_key \
    --images "sha256:c10779b369c6f2638e4c7483a3ab06f13b3f57497154b092c87e1b15088027a5 sha256:e6c2bcd817beeb94f05eaca2ca2fce5c9a24dc29bde89fbf839b652824304703" \
    --namespace default \
    --sender sender1
```

**Flags:**
- **--images** - Whitespace-separated sha256 digests of images sent from the instance (optional, either images or imagefile must be provided). Sending full docker image URIs with digests is also accepted, e.g. `relizaio/reliza-cli:latest@sha256:ebe68a0427bf88d748a4cad0a419392c75c867a216b70d4cd9ef68e8031fe7af`.
- **--imagefile** - Absolute path to file with image string or image k8s json (optional, either images or imagefile must be provided). Default value: `/resources/images`. Use `kubectl get po -o json | jq "[.items[] | {namespace:.metadata.namespace, pod:.metadata.name, status:.status.containerStatuses[]}]"` to obtain k8s json.
- **--imagestyle** - Set to "k8s" for k8s json image format (optional).
- **--namespace** - Namespace where images are being sent (optional, defaults to "default"). Namespaces are useful to separate different products deployed on the same instance.
- **--sender** - Unique sender within a single namespace (optional). Useful when different nodes stream only part of application deployment data — nodes should use the same namespace but different senders so their data does not overwrite each other.

## 15.9 List Product Feature Sets on an Instance Plan

The `devops listfeaturesets` command returns the per-product feature-set inventory of an instance's plan. For every product currently deployed on the plan, the response includes the product (uuid + name), the feature set currently mapped to it, and the full list of active feature sets the caller could switch that deployment to.

This is the discovery side of the integration with [versionfeatureset](#1511-version-feature-set-on-a-product) and [switchfeatureset](#1510-switch-product-feature-set-on-an-instance) — call `listfeaturesets` first to learn the product UUIDs and current feature-set UUIDs, then use them to drive a versioning or switch.

**FREEFORM-only**: requires a FREEFORM API key with `DEVOPS_READ` on the instance (or its parent cluster, via the cluster→child permission cascade).

Sample command using instance URI:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops listfeaturesets \
    -i freeform_api_id \
    -k freeform_api_key \
    --instanceuri "https://my.sandbox.example.com" \
    --namespace "production"
```

Sample command using instance UUID:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops listfeaturesets \
    -i freeform_api_id \
    -k freeform_api_key \
    --instance "instance-uuid" \
    --namespace "production"
```

**Flags:**
- **--instance** - Instance UUID (either this or `--instanceuri` is required).
- **--instanceuri** - Instance URI; resolved against the FREEFORM key's org (either this or `--instance` is required).
- **--namespace** - Namespace whose deployments to inspect (required for STANDALONE_INSTANCE and CLUSTER; ignored for CLUSTER_INSTANCE — the server pins the namespace to the instance's own namespace and any value passed is ignored).

**Output:** JSON array; one entry per product deployed in the namespace. Each entry has:

- `product { uuid, name }` and `currentFeatureSet { uuid, name }`;
- `integrateType` - the plan entry's mode: `FOLLOW` (newest release approved for the instance environment), `TARGET` (pinned release), `INTEGRATE`, `NONE` or `UNINSTALL`;
- `targetRelease` - the release the plan currently aims at (FOLLOW-resolved or pinned), `null` when nothing is selected;
- `deployedRelease` - the release the instance actually reports as running for this product (matched from agent data), `null` until something matched. This answers "what version is deployed" without any read access to the product;
- `availableFeatureSets [{ uuid, name, releases [...] }]` - every feature set the deployment could be switched to, each with its deployable releases, newest first (`ASSEMBLED` or later, capped at 20). Every release carries `uuid`, `version`, `lifecycle`, `createdDate` and `approvedForInstanceEnvironment`; any of them is a valid `--release` value for [switchfeatureset](#1510-switch-product-feature-set-on-an-instance).

The release fields require ReARM backend 26.09 or newer and rearm-cli **26.09.1 or newer**; against an older backend the CLI transparently falls back to the names-only output.

## 15.10 Switch Product Feature Set on an Instance

The `devops switchfeatureset` command changes which feature set is deployed for a given product on an instance plan. The new feature set must be a branch on the same product. ReARM CD picks the change up on its next reconcile.

Which release rolls depends on the plan entry's integrate type. By default the entry keeps its type and `FOLLOW` resolves to the newest release of the new feature set that is approved for the instance environment - you do not pick the version. To deploy a **specific release**, pass `--release` with one of the candidates returned by [listfeaturesets](#159-list-product-feature-sets-on-an-instance-plan) under `availableFeatureSets[].releases[]` (uuid or exact version): the entry becomes `TARGET`, pinned to that release, until changed. Pass `--follow` to return a pinned entry to `FOLLOW`. The server rejects a release that is not `ASSEMBLED` or later or that does not belong to the new feature set. `--release` and `--follow` need rearm-cli **26.09.1 or newer** and a 26.09+ backend.

**FREEFORM-only**: requires a FREEFORM API key with `DEVOPS_WRITE` on the instance (or its parent cluster).

Sample command using instance URI:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops switchfeatureset \
    -i freeform_api_id \
    -k freeform_api_key \
    --instanceuri "https://my.sandbox.example.com" \
    --product "product-uuid" \
    --featureset "feature-set-uuid" \
    --namespace "production"
```

Pin a specific release of the feature set (version or uuid from `listfeaturesets`):

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops switchfeatureset \
    -i freeform_api_id \
    -k freeform_api_key \
    --instanceuri "https://my.sandbox.example.com" \
    --product "product-uuid" \
    --featureset "feature-set-uuid" \
    --release "26.09.4" \
    --namespace "production"
```

**Flags:**
- **--instance** - Instance UUID (either this or `--instanceuri` is required).
- **--instanceuri** - Instance URI; resolved against the FREEFORM key's org (either this or `--instance` is required).
- **--product** - UUID of the PRODUCT component whose deployment to switch (required).
- **--featureset** - UUID of the new feature set (branch on the same product) to switch the deployment to (required).
- **--namespace** - Namespace of the deployment to switch (required for STANDALONE_INSTANCE / CLUSTER; ignored for CLUSTER_INSTANCE).
- **--release** - Pin the deployment to this release of the new feature set: uuid or exact version, one of `availableFeatureSets[].releases[]` from `listfeaturesets` (optional; the plan entry becomes `TARGET`).
- **--follow** - Return the deployment to `FOLLOW`: newest release approved for the instance environment (optional, mutually exclusive with `--release`).

**Output:** JSON of the updated instance.

## 15.11 Version Feature Set on a Product

The `devops versionfeatureset` command spins up a new feature set on a PRODUCT, copying the BASE feature set's dependency configuration and re-pointing the listed dependencies to the supplied branches. The new feature set is named after the first override branch, gets `autoIntegrate=ENABLED`, and an auto-integrate run is triggered before the call returns — so the new feature set picks up the latest releases from the overridden branches automatically.

A typical flow is: a developer pushes a feature branch on a constituent component (e.g. `backend`) to CI; once the build runs the ReARM `getversion` step the branch is registered. Calling `versionfeatureset` with that component+branch then creates a new product feature set wired to that branch, and `switchfeatureset` points an instance at it for testing.

Each override identifies its component either by `componentUuid` (UUID) or by `(vcsUri, repoPath)` — the latter reuses the same component-by-VCS lookup other commands use. The override `branch` is the **name** of the branch on the resolved component; the branch must already exist (no auto-creation).

**FREEFORM-only**: requires a FREEFORM API key with `VERSION_FEATURESET` permission function granted at scope `COMPONENT` on the product. A `READ_ONLY`-or-stronger key with the function is sufficient; the function is the gate.

Sample command using component UUIDs:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops versionfeatureset \
    -i freeform_api_id \
    -k freeform_api_key \
    --product "product-uuid" \
    --overrides '[{"componentUuid":"backend-component-uuid","branch":"my-feature-branch"}]'
```

Sample command using VCS URI + repo path:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    devops versionfeatureset \
    -i freeform_api_id \
    -k freeform_api_key \
    --product "product-uuid" \
    --overrides '[{"vcsUri":"https://github.com/org/repo","repoPath":"backend","branch":"my-feature-branch"}]'
```

Multiple overrides in the same call:

```bash
--overrides '[
  {"componentUuid":"backend-uuid","branch":"my-feature-branch"},
  {"componentUuid":"rebom-uuid","branch":"my-feature-branch"}
]'
```

When multiple overrides are supplied with different branch names, the new feature set is named after the first override's branch arbitrarily.

**Flags:**
- **--product** - UUID of the PRODUCT component to version (required, always by UUID).
- **--overrides** - JSON array of dependency-branch overrides (required). Each entry: `{"componentUuid":"...","branch":"..."}` or `{"vcsUri":"...","repoPath":"...","branch":"..."}`.

**Validation:**
- The product must exist and be of type PRODUCT.
- Each override must resolve a component (by UUID or `(vcsUri, repoPath)`) and a branch (by name on that component).
- Every override component must already be a dependency of the product's BASE feature set — overrides are pure branch tweaks, not new dependencies.
- A feature set with the chosen new name must not already exist on the product.

**Output:** JSON of the newly-created `Branch` (the new feature set), including its UUID for use as the input to a subsequent `switchfeatureset` call.
## 15.12 Report Deployment Failures From a CD Agent

Reports deployment failure events for an instance. Failures are surfaced in the ReARM Instance view, so a broken deploy is visible in ReARM instead of only in the CD agent's pod logs.

Batch form (what a reconcile loop should use — one call per iteration, not one per failure):

```bash
rearm devops instevent -i $APIKEYID -k $APIKEY --eventsfile ./events.json
```

Single-event form:

```bash
rearm devops instevent -i $APIKEYID -k $APIKEY \
  --deployment traefik \
  --namespace traefik \
  --phase HELM_INSTALL \
  --failureclass RBAC_FORBIDDEN \
  --message "UPGRADE FAILED: could not get clusterroles" \
  --detailfile ./helm-stderr.txt
```

**Flags:**
- **--deployment** - name of the deployment that failed (required unless `--events`/`--eventsfile` is used).
- **--namespace** - namespace of the deployment. Required when authenticating with a CLUSTER-scoped API key, since that key covers many namespaces and the namespace is what resolves the owning instance.
- **--sender** - unique sender within a single namespace (optional).
- **--phase** - reconcile stage: `VALUES_MERGE`, `TAG_REPLACE`, `SECRETS`, `HELM_INSTALL`, `HELM_UNINSTALL`, `WATCHER_INSTALL`, `BACKUP` (optional, defaults to `UNKNOWN`).
- **--failureclass** - cause: `RBAC_FORBIDDEN`, `CHART_NOT_FOUND`, `TIMEOUT`, `IMAGE_PULL`, `VALUES_INVALID`, `PRECONDITION_MISSING` (optional, defaults to `UNKNOWN`).
- **--message** - one-line failure summary (optional).
- **--detail** / **--detailfile** - failure detail such as captured stderr, inline or from a file (optional).
- **--fingerprint** - stable dedup key for this fault (optional, derived when omitted).
- **--featureset**, **--product**, **--targetrelease** - UUIDs for context (optional).
- **--attemptedat** - RFC3339 time of the failed attempt (optional, defaults to now).
- **--events** / **--eventsfile** - JSON array of event objects for batch reporting, inline or from a file. Each object uses the same field names as the flags above (`deploymentName`, `namespace`, `phase`, `failureClass`, `message`, `detail`, `fingerprint`, `featureSet`, `product`, `targetRelease`, `attemptedAt`).

**Deduplication:** ReARM keys failures on `(namespace, deploymentName, fingerprint)`. A failure that repeats on every reconcile updates one record's last-seen timestamp and occurrence count rather than creating new records. Supply `--fingerprint` when the agent can compute a stable one; otherwise it is derived from the deployment, phase, failure class and a normalized message (uuids, digests, timestamps and bare numbers are normalized out, so a message embedding volatile tokens still dedupes).

**Redaction:** `--detail` and `--message` are scrubbed of credential-looking material (assignments to password/secret/token/apikey-style keys including camelCase variants, `Authorization` headers, PEM private-key blocks, JWTs, and credentials embedded in URLs) and truncated before anything leaves the cluster. Helm output can echo rendered values, so raw stderr is never transmitted as-is. Redaction is intentionally aggressive — a lost diagnostic line is cheaper than a leaked credential.

**Resolution:** there is no explicit "resolved" event. ReARM infers resolution from silence — a failure that stops being re-reported is treated as fixed and ages out. Report a live failure on every reconcile for as long as it persists.

**Output:** JSON with `status` and the count of `accepted` events.

## 15.13 Check the Images of a Rendered Chart

The `devops checkimages` command reads rendered Kubernetes manifests (the output of `helm template`) and checks every container image in them against the images ReARM lists. An image passes only when ReARM lists its name **and** the rendered reference carries the digest ReARM lists for it. A known name with another digest, or with a tag only, fails. The command changes nothing: it reads the manifests and the list and prints a result.

```bash
helm template my-release ./chart -f values.yaml --namespace my-namespace | \
docker run --rm -i registry.relizahub.com/library/rearm-cli \
    devops checkimages \
    -i instance_api_id \
    -k instance_api_key \
    --namespace my-namespace \
    --rendered -
```

**Flags:**
- **--rendered** - File with the rendered manifests, or `-` for standard input (required). The rendered text can hold resolved secrets: the command only reads it and prints none of it except image references and object names.
- **--format** - `text` (default) or `json`
- **--passthrough** - After a pass, write the manifests to stdout exactly as they were read; write no manifest when the check fails or cannot run. Needs `--resultfile`. Made for a Helm post-renderer.
- **--resultfile** - With `--passthrough`: the file the result is written to. It must not exist: the command creates it and never overwrites a file.
- **--tagsource**, **--type** - Take the list from a CycloneDX or text file instead of ReARM
- **--product** with **--version** or **--env** - Take the list of a product release
- **--instance**, **--instanceuri**, **--revision**, **--statetype**, **--namespace** - Take the list of an instance, as in `devops replacetags`. With an instance or cluster API key and none of the source flags, the key's own instance is used.

Name exactly one source of the list.

**What a pass means.** A pass vouches for the bytes the command read, and for nothing else. A chart can render differently from one run to the next: it can ask the cluster with `lookup`, look at the cluster's capabilities, tell an install from an upgrade, or use a random value or the time. So a pass on the output of `helm template` does not prove what a later `helm install` or `helm upgrade` of the same chart applies. To gate a deployment, check the manifests that are applied: let Helm give them to the command as its post-renderer (below), or apply exactly the text that was checked. Every JSON result carries `inputBytes` and `inputSha256`, the length and the SHA-256 of the bytes read, so that you can compare them with the bytes you apply.

**Passing the manifests on.** With `--passthrough --resultfile <file>` the command reads the manifests, checks them, and after a pass writes them to stdout byte for byte; the result goes to the file. When the check fails (exit 3) or cannot run (exit 1 or 2) no manifest is written, so nothing can be applied by mistake.

```bash
helm template my-release ./chart -f values.yaml --namespace my-namespace | \
rearm devops checkimages -i instance_api_id -k instance_api_key \
    --namespace my-namespace --rendered - \
    --passthrough --resultfile result.txt > checked.yaml
```

Go by the exit code: `checked.yaml` holds the manifests only when the command ended with 0.

This is the form a Helm post-renderer needs: Helm gives the post-renderer the manifests it is about to apply, and applies what the post-renderer writes. Helm 4 runs a post-renderer as a plugin of type `postrenderer/v1`: point the plugin's command at `rearm` with the arguments `devops checkimages --rendered - --passthrough`, give `--resultfile` and `--namespace` as post-renderer arguments or as the environment variables `REARM_RESULTFILE` and `REARM_NAMESPACE`, and give the credentials as environment variables of the Helm process (`REARM_URI`, `REARM_APIKEYID`, `REARM_APIKEY`). Helm 4 passes a chart's hooks to the post-renderer together with its other templates; Helm 3 does not pass hooks. The files of a chart's `crds/` directory do not go through a post-renderer: check them separately, or install with `--skip-crds`.

**What is read.** Every `image` of the lists `containers`, `initContainers` and `ephemeralContainers`, and `image.reference` of `volumes`, wherever they appear in a document: Pods, Deployments, StatefulSets, DaemonSets, Jobs, CronJobs, the items of a List, and custom resources that embed a pod template. Hooks and sub-charts are part of the rendered output and are read. The command goes by these field names, not by the kind of the object, so it also reads them in an object that describes pods without being one, such as an admission policy.

**Policy objects and patterns.** An admission policy can hold a container list as a pattern, for example a Kyverno `validate` pattern with `image: "!*:latest"`. In an object that is not a Pod, PodTemplate, ReplicationController, Deployment, StatefulSet, DaemonSet, ReplicaSet, Job or CronJob, an `image` value that holds a wildcard or an operator (one of `*`, `?`, `!`, `|`, `&`, `<`, `>`) and none of `{`, `}`, `$` is taken as a pattern, not as an image: it is counted in `patternsNotChecked` and not checked. No container runtime can pull such a text. In a Pod or one of the workloads named above the same text fails as `BAD_REFERENCE`. A plain image reference in a policy is checked like any other image, whether it is an exact-match pattern (`image: nginx`) or a container the policy adds: list the image on ReARM with its digest, or write the rule another way (with a wildcard, or as a condition instead of a pattern). There is no flag to skip an object.

**What is not read.** An image in a custom resource field of another name (for example `spec.image` of an operator's resource), an image named inside a ConfigMap, an argument or an environment variable, and anything an operator, a controller or an admission webhook starts or changes at run time. The check covers what is rendered, as rendered.

**Names.** `redis`, `docker.io/redis` and `docker.io/library/redis` are the same image; a registry is compared without regard to case; a registry port is part of the name. The tag is not compared: the digest decides. Only `sha256` digests are accepted. When ReARM lists one image name with several digests (two releases in one namespace), any of them passes. When one release's image is recorded with several SHA-256 digests, the first is the one compared, which is the one `devops replacetags` writes.

**Third-party images** are checked like your own: register them on ReARM so that they are in the list with their digest. There is no allow-list. A chart whose templates cannot render an image with a digest fails this check.

**Reasons.** Each failing image is reported with one reason:

| Reason | Meaning |
|---|---|
| `NOT_IN_OBOM` | ReARM does not list this image name |
| `NO_DIGEST_IN_REFERENCE` | the rendered reference has a tag only, or neither tag nor digest |
| `DIGEST_MISMATCH` | the rendered digest is not one ReARM lists for this name |
| `OBOM_HAS_NO_DIGEST` | ReARM lists the name without a digest |
| `UNSUPPORTED_DIGEST` | the rendered digest is not `sha256:` and 64 lower-case hexadecimal characters |
| `BAD_REFERENCE` | the image field is empty or is not an image reference (for example text of a template that was not resolved). A pattern in a policy object is not a failure, see "Policy objects and patterns" |
| `UNREADABLE_DOCUMENT` | a document of the input could not be read as YAML; the check does not pass what it cannot read |

**Output.** With `--format json` one line on stdout:

```json
{"formatVersion":1,"kind":"IMAGE_CHECK","result":"FAILED","listSource":"KEY_INSTANCE","inputBytes":1873,"inputSha256":"2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae","documents":1,"images":2,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":0,"failed":1,"failuresListed":1,"failures":[{"reason":"NOT_IN_OBOM","image":"docker.io/library/busybox:1.36","obomDigests":[],"document":1,"objectKind":"Deployment","objectNamespace":"shop","objectName":"web","path":"spec.template.spec.initContainers[0]","container":"wait"}]}
```

Every key is always present. `failures` lists at most 100 failures (`failed` is the whole count); texts taken from the manifests are cut (an image at 256 bytes) and made printable. Within format version 1 keys may be added; none is changed or removed. `containersWithoutImage` counts container entries that have no `image` field, and `patternsNotChecked` counts patterns (see above); they are not failures. In the JSON form the characters `<`, `>` and `&` of a text are written as `\u003c`, `\u003e` and `\u0026`; a JSON parser returns the characters themselves. `inputBytes` and `inputSha256` are the length and the SHA-256 of the bytes read (the two values in the sample are examples); the text form does not show them.

**Exit codes:** 0 passed (also when the documents hold no image); 3 failed, the result is written and names every failing image; 2 a flag is missing or wrong; 1 the check could not run (the input or the list could not be read, the input holds no document at all, or the input is over 64 MiB or 10000 documents). Only with 0 and 3 is there a result: on stdout, or with `--passthrough` in the result file. An empty input is not a pass.
