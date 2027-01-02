![Docker Image CI](https://github.com/relizaio/rearm-cli/actions/workflows/github_actions.yml/badge.svg?branch=main)
[![Go Report Card](https://goreportcard.com/badge/github.com/relizaio/rearm-cli)](https://goreportcard.com/report/github.com/relizaio/rearm-cli)

# ReARM CLI
This tool allows for command-line interactions with [ReARM](https://github.com/relizaio/rearm), website at [https://rearmhq.com](https://rearmhq.com). ReARM is a Release-Level Supply Chain Evidence Platform. It allows to manage software and hardware releases with their Metadata, including SBOMs / xBOMs and other security artifacts. It supports BOMs in [CycloneDX](https://cyclonedx.org/) (primarily) and [SPDX](https://spdx.org/) standards.

Community forum and support is available via [Discord](https://discord.com/invite/UTxjBf9juQ) - use #rearm channel.

Container image URI: registry.relizahub.com/library/rearm-cli.

## Download ReARM CLI
We're now using GitHub Releases for distribution. You can find the latest releases at https://github.com/relizaio/rearm-cli/releases.


## Authentication
It is possible to set authentication data via:
1. explicit flags (`-i` for API Key ID, `-k` for API Key, `-u` for ReARM Uri)
2. [browser login](#browser-login) (`rearm login -u rearm_server_uri` with no key flags), which stores a session instead of a key secret
3. [login command with key flags](#5-use-case-persist-rearm-credentials-in-a-config-file) 
4. [GitHub Actions identity token](#github-actions-identity-token) (`--auth github-oidc` or `REARM_AUTH=github-oidc`): no secret at all
5. or following environment variables:

- `REARM_APIKEYID` - for API Key ID
- `REARM_APIKEY` - for API Key itself
- `REARM_URI` - for ReARM Uri

All calls to ReARM go through the [rearm-client-go](https://github.com/relizaio/rearm-client-go) library, which exchanges the key for a short-lived access token on servers that offer the programmatic endpoint and falls back to the classic `/graphql` endpoint on older servers.

In API-key mode the CLI keeps the exchanged access token in `~/.rearm.env.tokens` (mode 0600, beside `.rearm.env`, under the same `.rearm.env.lock`), keyed by server, key id and a keyed digest of the secret (the secret itself is never written), and reuses it until a minute before its one-hour expiry, so repeated commands make one call each instead of two and parallel commands of one key share one exchange. `REARM_NO_TOKEN_CACHE=true` turns the cache off for callers that must not write to disk, and a home directory that cannot be written just means no cache. The cache follows `--config`: it sits beside whatever credentials file `--config` names, so keep that off shared or network volumes. In a CI job (`CI`, `GITHUB_ACTIONS`, `GITLAB_CI` or `TF_BUILD` true, or `JENKINS_URL` set) the cache is off unless `REARM_TOKEN_CACHE=true`, because a persistent runner's home directory is shared by every job on it. Set `REARM_NO_TOKEN_CACHE=true` in image builds (a `RUN` line that runs `rearm` would otherwise leave the token in the image layer) and on shared hosts. A cache file that is not mode 0600 and owned by the caller is ignored and rewritten. `rearm logout` removes it.

# Table of Contents - Use Cases
1. [Get Version Assignment From ReARM](#1-use-case-get-version-assignment-from-rearm)
2. [Send Release Metadata to ReARM](#2-use-case-send-release-metadata-to-rearm)
3. Find Releases by Parameters:
   1. [Check If Artifact Hash Already Present In Some Release](#3a-use-case-check-if-deliverable-hash-already-present-in-some-release)
   2. [Get Release By Version](#3b-use-case-get-release-by-version)
   3. [Export or Score the Merged Release SBOM](#3c-use-case-export-or-score-the-merged-release-sbom)
   4. [Get Release By Commit](#3d-use-case-get-release-by-commit)
4. [Request Latest Release Per Component Or Product](#4-use-case-request-latest-release-per-component-or-product)
5. [Persist ReARM Credentials in a Config File](#5-use-case-persist-rearm-credentials-in-a-config-file)
6. [Create New Component in ReARM](#6-use-case-create-new-component-in-rearm)
7. [Synchronize Live Git Branches with ReARM](#7-use-case-synchronize-live-git-branches-with-rearm)
    1. [Synchronize GitHub Custom Properties with ReARM](#7a-use-case-synchronize-github-custom-properties-with-rearm)
    2. [Set Repository Properties from CI](#7b-use-case-set-repository-properties-from-ci)
8. [Add Outbound Deliverables to Release](#8-use-case-add-outbound-deliverables-to-release)
9. [xBOM Utilities](docs/bomutils.md)
    1. [Fix incorrect OCI purl generated via cdxgen](docs/bomutils.md#91-fix-incorrect-oci-purl-generated-via-cdxgen)
    2. [BOM Enrichment with BEAR](docs/bomutils.md#92-bom-enrichment-with-bear)
    3. [Convert SPDX to CycloneDX](docs/bomutils.md#93-convert-spdx-to-cyclonedx)
    4. [Merge Multiple BOMs](docs/bomutils.md#94-merge-multiple-boms)
    5. [Score an SBOM against CISA, NTIA and FDA minimum elements](docs/bomutils.md#95-score-an-sbom-against-cisa-ntia-and-fda-minimum-elements)
10. [Finalize Release After CI Completion](#10-use-case-finalize-release-after-ci-completion)
11. [Transparency Exchange API (TEA) Commands](docs/tea.md)
    1. [Transparency Exchange API (TEA) Discovery](docs/tea.md#111-transparency-exchange-api-tea-discovery)
    2. [Complete TEA Flow - Product and Component Details](docs/tea.md#112-complete-tea-flow---product-and-component-details)
    3. [Authentication](docs/tea.md#113-authentication)
    4. [Exit codes](docs/tea.md#114-exit-codes)
    5. [Changes from earlier versions](docs/tea.md#115-changes-from-earlier-versions)
    6. [Machine mode](docs/tea.md#116-machine-mode)
12. [Oolong TEA Server Content Management Commands](docs/oolong.md)
    1. [Add Product](docs/oolong.md#121-add-product)
    2. [Add Component](docs/oolong.md#122-add-component)
    3. [Add Component Release](docs/oolong.md#123-add-component-release)
    4. [Add Product Release](docs/oolong.md#124-add-product-release)
    5. [Add Artifact](docs/oolong.md#125-add-artifact)
    6. [Add Artifact to Releases](docs/oolong.md#126-add-artifact-to-releases)
13. [VCS-based Component Resolution](#13-use-case-vcs-based-component-resolution)
    1. [Creating Components](#141-creating-components)
    2. [Getting Versions](#142-getting-versions)
    3. [Adding Releases](#143-adding-releases)
    4. [Monorepo Support](#144-monorepo-support)
14. [Add Artifacts to Existing Release](#14-use-case-add-artifacts-to-existing-release)
15. [DevOps Commands](docs/devops.md)
    1. [Export Instance CycloneDX BOM](docs/devops.md#151-export-instance-cyclonedx-bom)
    2. [Set Sealed Secret Certificate on Instance](docs/devops.md#152-set-sealed-secret-certificate-on-instance)
    3. [Replace Tags on Deployment Templates for GitOps](docs/devops.md#153-replace-tags-on-deployment-templates-for-gitops)
    4. [Retrieve Instance Properties and Secrets](docs/devops.md#154-retrieve-instance-properties-and-secrets)
    5. [Override and Get Merged Helm Chart Values](docs/devops.md#155-override-and-get-merged-helm-chart-values)
    6. [Get Deliverable Download Secrets](docs/devops.md#156-get-deliverable-download-secrets)
    7. [Check if Instance Has Sealed Secret Certificate](docs/devops.md#157-check-if-instance-has-sealed-secret-certificate)
    8. [Send Deployment Metadata From Instance](docs/devops.md#158-send-deployment-metadata-from-instance)
    9. [List Product Feature Sets on an Instance Plan](docs/devops.md#159-list-product-feature-sets-on-an-instance-plan)
    10. [Switch Product Feature Set on an Instance](docs/devops.md#1510-switch-product-feature-set-on-an-instance)
    11. [Version Feature Set on a Product](docs/devops.md#1511-version-feature-set-on-a-product)
    12. [Report Deployment Failures From a CD Agent](docs/devops.md#1512-report-deployment-failures-from-a-cd-agent)
16. [Probe SBOM](#16-use-case-probe-sbom)
17. [Download Artifact](#17-use-case-download-artifact)
18. [Register PullRequest with ReARM](#18-use-case-register-pullrequest-with-rearm)
19. [AI Agent Commands](docs/agentic.md)
    1. [Session lifecycle (init / touch / close)](docs/agentic.md#1-session-lifecycle-commands)
    2. [Commit trailer format](docs/agentic.md#2-commit-trailer-format)
    3. [Shipping commit metadata with trailers](docs/agentic.md#3-shipping-commit-metadata-to-rearm-with-trailers)
20. [Send Batched Release Metadata to ReARM](#20-use-case-send-batched-release-metadata-to-rearm)

## 1. Use Case: Get Version Assignment From ReARM

This use case requests Version from ReARM for our component. Note that component schema must be preset on ReARM prior to using this API. API key must also be generated for the component from ReARM.

Sample command for semver version schema:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getversion    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    -b main    \
    --pin 1.2.patch
```

Sample command with commit details for a git commit:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getversion    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    -b main    \
    --vcstype git \
    --commit $CI_COMMIT_SHA \
    --commitmessage $CI_COMMIT_MESSAGE \
    --vcsuri $CI_PROJECT_URL \
    --date $(git log -1 --date=iso-strict --pretty='%ad')
```

Sample command to obtain only version info and skip creating the release:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getversion    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    -b main    \
    --onlyversion
```

Sample command using VCS-based component resolution:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getversion    \
    -i organization_wide_rw_api_id    \
    -k organization_wide_rw_api_key    \
    --vcsuri github.com/myorg/myapp    \
    -b main
```

This approach identifies the component by VCS URI instead of component UUID, simplifying CI/CD integration. For monorepos with multiple components in one repository, add `--repo-path` to specify the subdirectory (e.g., `--repo-path frontend`).

Flags stand for:

- **getversion** - command that denotes we are obtaining the next available release version for the branch. Note that if the call succeeds, the version assignment will be recorded and will not be given again by ReARM, even if it is not consumed. It will create the release with 'PENDING' lifecycle.
- **-i** - flag for component api id (required).
- **-k** - flag for component api key (required).
- **-b** - flag to denote branch (required). If the branch is not recorded yet, ReARM will attempt to create it.
- **component** - flag to denote component uuid or name (optional). Required if organization-wide read-write key is used, ignored if component specific api key is used. A name must be unique among the active components and products of the organization. With `--createcomponent`, a name no component carries yet creates the component under that name. With `--vcsuri`, a name must be the name of a component of that repository.
- **--pin** - flag to denote branch pin (optional for existing branches, required for new branches). If supplied for an existing branch and pin is different from current, it will override current pin.
- **--vcsuri** - flag to denote vcs uri (optional). This flag is needed if we want to set a commit for the release. However, soon it will be needed only if the vcs uri is not yet set for the component.
- **--vcstype** - flag to denote vcs type (optional). Supported values: git, svn, mercurial. As with vcsuri, this flag is needed if we want to set a commit for the release. However, soon it will be needed only if the vcs uri is not yet set for the component.
- **--commit** - flag to denote vcs commit id or hash (optional). This is needed to provide source code entry metadata into the release.
- **--commitmessage** - flag to denote vcs commit message (optional). Alongside *commit* flag this would be used to provide source code entry metadata into the release.
- **--commits** - flag to provide base64-encoded list of commits in the format *git log --date=iso-strict --pretty='%H|||%ad|||%s|||%an|||%ae' | base64 -w 0* (optional). If *commit* flag is not set, top commit will be used as commit bound to release. Mutually exclusive with *--commitsfile*.
- **--commitsfile** - path to a file containing the same base64-encoded commits payload as *--commits* (optional). Useful in CI environments where the shell's maximum argument length would be exceeded by passing the full string on the command line. Mutually exclusive with *--commits*.
- **--date** - flag to denote date time with timezone when commit was made, iso strict formatting with timezone is required, i.e. for git use git log --date=iso-strict (optional).
- **--vcstag** - flag to denote vcs tag (optional). This is needed to include vcs tag into commit, if present.
- **--scearts** - JSON array of Source-Code-Entry Artifacts to attach to the SCE at version-resolution time (optional). Same JSON shape as on `addrelease` (see `addrelease` use case below). Use this to deliver `SIGNATURE` + `SIGNED_PAYLOAD` pairs (and / or `BOM`s) early so component-level CEL gates that key on `release.commits[].signature.state` see a real verdict when the release is created, instead of evaluating against a still-null signature at create time and rejecting the release before the build's `addrelease` ever runs. Backend support: ReARM ≥ May 2026. Idempotent against a later `addrelease --scearts` that re-submits the same pair — duplicate `(signature, signed_payload)` rows with the same `signedCommitSha` tag verify to the same verdict.
- **--metadata** - flag to set version metadata (optional). This may be semver metadata or custom version schema metadata.
- **--modifier** - flag to set version modifier (optional). This may be semver modifier or custom version schema metadata.
- **--manual** - flag to indicate a manual release (optional). Sets lifecycle as 'DRAFT', otherwise 'PENDING' lifecycle is set.
- **--onlyversion** - boolean flag to skip creation of the release (optional). Default is false.
- **--rebuild** - boolean flag to opt in to reusing an existing version assignment for this commit on this branch (optional). Default is false. Without this flag, getversion fails when a version was already minted for this `(component, branch, commit)` tuple — guards CI against two events on the same head (e.g. `push` and `pull_request`) racing into separate releases. With `--rebuild`, the existing version is returned, so an intentional re-issue of an artifact for the same commit stays idempotent. No effect when `--commit` is not supplied (manual mints, marketing-version requests).
- **--repo-path** - Repository path for monorepo components (optional).
- **--action** - Bump action name: bump | bumppatch | bumpminor | bumpmajor | bumpdate (optional).
- **--createcomponent** - flag to create component if it doesn't exist (optional). Looked up by `--component` when that is a name, otherwise by `--vcsuri` (and optionally `--repo-path`). Needs `--vcsuri` and a key that may create components. **Requires organization-wide read-write API key.** When set and the component doesn't exist, it will be automatically created.
- **--createcomponent-version-schema** - version schema for the new component (optional). Only used with `--createcomponent`. Supported values: semver, calver_reliza, calver_ubuntu, calver_yy_mm, calver_yyyy_mm, calver_yy_0m, calver_yyyy_0m, custom based on options in Reliza Versioning (see [here](https://github.com/relizaio/versioning?tab=readme-ov-file#25-known-version-elements)). **Requires organization-wide read-write API key.**
- **--createcomponent-branch-version-schema** - feature branch version schema for the new component (optional). Only used with `--createcomponent`. Same supported values as `--createcomponent-version-schema`. **Requires organization-wide read-write API key.**
- **--createcomponent-name** - display name for the new component (optional). Only used with `--createcomponent`, when `--component` is not a name. If not set, ReARM will derive the name from the VCS URI. With a name in `--component` leave it out: that name is used, and a different value here is refused. **Requires organization-wide read-write API key.**
- **--vcs-display-name** - Display name for VCS repository (optional, used when auto-creating VCS - if not set when auto-creating VCS would resolve to ReARM defaults).
- **--perspective** - perspective UUID (optional). When supplied together with `--createcomponent` and the component does not yet exist, the auto-created component is assigned to this perspective. **Requires a FREEFORM API key with WRITE permission on the perspective (or a broader scope that covers it)** — organization-wide read-write keys are also accepted because they cover any perspective implicitly. Ignored when the component already exists.
- **--pr-identity** - SCM-side identity of the PR / MR / change-list (optional, string). When set together with source code entry input (commit/sce details) and **without** `--onlyversion`, getversion also upserts a first-class PullRequest entity in ReARM keyed by `(target VCS, identity)` and advances its head to the SCE just persisted. Same flag set is also accepted on `addrelease` (see `addrelease` use case below); the upsert is idempotent on `(targetVcs, identity)` so running both is safe.
- **--pr-state** - PR state (optional, required when `--pr-identity` is set). Supported values: `OPEN`, `CLOSED`, `MERGED`.
- **--pr-title** - PR title (optional).
- **--pr-source-branch-name** - source branch name (optional, the branch the PR is being merged from).
- **--pr-target-branch-name** - target branch name (optional, the branch the PR is being merged into, e.g. `main`).
- **--pr-endpoint** - URL of the PR in the upstream SCM (optional).

Sample command using a FREEFORM key scoped to a perspective to auto-create the component into that perspective:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getversion    \
    -i freeform_perspective_write_api_id    \
    -k freeform_perspective_write_api_key    \
    --vcsuri github.com/myorg/myapp    \
    --repo-path frontend    \
    -b main    \
    --createcomponent    \
    --perspective 4b272da8-2fea-4f13-a6a4-8e6e746c6e86
```

## 2. Use Case: Send Release Metadata to ReARM

This use case is commonly used in the CI workflow to stream Release metadata to ReARM. As in previous case, API key must be generated for the component on ReARM prior to sending release details.

Sample command to send release details:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addrelease    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    -b master    \
    -v 20.02.3    \
    --vcsuri github.com/registry.relizahub.com/library/rearm-cli    \
    --vcstype git    \
    --commit 7bfc5ce7b0da277d139f7993f90761223fa54442    \
    --vcstag 20.02.3    \
    --odelid registry.relizahub.com/library/rearm-cli    \
    --odelbuildid 1    \
    --odelcimeta Github Actions    \
    --odeltype CONTAINER    \
    --odeldigests sha256:4e8b31b19ef16731a6f82410f9fb929da692aa97b71faeb1596c55fbf663dcdd
```

Sample command with all three artifact types (Source Code Entry, Release, and Deliverable artifacts):

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addrelease    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    -b main    \
    -v 1.0.0    \
    --vcsuri github.com/myorg/myapp    \
    --vcstype git    \
    --commit abc123def456    \
    --vcstag v1.0.0    \
    --date 2025-11-20T15:30:00Z    \
    --scearts '[{"displayIdentifier":"build-log","type":"BUILD_META","storedIn":"REARM","filePath":"./build.log"}]'    \
    --releasearts '[{"displayIdentifier":"release-notes-v1.0.0","type":"RELEASE_NOTES","storedIn":"EXTERNALLY","downloadLinks":[{"uri":"https://docs.example.com/releases/v1.0.0","content":"Release Notes"}]},{"displayIdentifier":"security-report","type":"USER_DOCUMENT","storedIn":"REARM","filePath":"./security-report.pdf"}]'    \
    --odelid myapp-docker-image    \
    --odeltype CONTAINER    \
    --odeldigests sha256:abc123def456    \
    --odelartsjson '[{"displayIdentifier":"myapp-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","inventoryTypes":["SOFTWARE"],"filePath":"./sbom.json"},{"displayIdentifier":"myapp-attestation","type":"ATTESTATION","storedIn":"REARM","filePath":"./attestation.json"}]'
```

**Understanding Artifact Types:**

The addrelease command supports three types of artifacts, each serving a different purpose:

1. **Source Code Entry Artifacts (`--scearts`)**: Artifacts attached to the commit/source code entry
   - Examples: Source Code SBOM
   - Use when: The artifact is specific to the source code at that commit

2. **Release Artifacts (`--releasearts`)**: Artifacts attached directly to the release
   - Examples: Release notes, security reports, user documentation, certifications
   - Use when: The artifact describes or documents the release as a whole

3. **Deliverable Artifacts (`--odelartsjson`)**: Artifacts attached to specific deliverables
   - Examples: SBOMs, attestations, signatures
   - Use when: The artifact is specific to a deliverable (container, binary, package)
   - Note: Must have one `--odelartsjson` entry per `--odelid` deliverable

A VEX or SAFETY_CONTEXT artifact is refused in any of these lists: `addrelease` stores it but never imports it. Upload it with `addartifact` once the release's SBOM is indexed (see "Add a VEX or SAFETY_CONTEXT Document"). `--allow-import-failure`, given on the command line, sends it anyway, stored without an import.

**Using Tags on Artifacts:**

Tags can be added to artifacts in `--releasearts`, `--scearts`, and `--odelartsjson` using the `tags` field. Tags are key-value pairs useful for categorization, filtering, and metadata.

Example with tags on release artifacts:
```bash
--releasearts '[{"displayIdentifier":"security-report","type":"USER_DOCUMENT","storedIn":"REARM","filePath":"./security-report.pdf","tags":[{"key":"category","value":"security"},{"key":"reviewed","value":"true"}]}]'
```

Example with tags on SCE artifacts:
```bash
--scearts '[{"displayIdentifier":"source-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","filePath":"./source-sbom.json","tags":[{"key":"generator","value":"cdxgen"},{"key":"scope","value":"source"}]}]'
```

Example with tags on deliverable artifacts:
```bash
--odelartsjson '[{"displayIdentifier":"container-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","inventoryTypes":["SOFTWARE"],"filePath":"./sbom.json","tags":[{"key":"format","value":"cyclonedx"},{"key":"version","value":"1.5"}]}]'
```

Example with nested artifacts (artifacts within artifacts) with tags:
```bash
--odelartsjson '[{"displayIdentifier":"main-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","filePath":"./main-sbom.json","tags":[{"key":"primary","value":"true"}],"artifacts":[{"displayIdentifier":"nested-vex","type":"VEX","storedIn":"REARM","filePath":"./vex.json","tags":[{"key":"type","value":"openvex"}]}]}]'
```

**Artifact Coverage Type Tags:**

To tag artifacts with coverage types (e.g., DEV, TEST, BUILD_TIME), include `COVERAGE_TYPE` tags in the artifact JSON `tags` field. These tags indicate the type of dependencies included in the artifact and can be used to filter artifacts during BOM export.

Supported coverage type values: `DEV`, `TEST`, `BUILD_TIME`.

Example with a single coverage type:
```bash
--odelartsjson '[{"displayIdentifier":"dev-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","filePath":"./sbom.json","tags":[{"key":"COVERAGE_TYPE","value":"DEV"}]}]'
```

Example with multiple coverage types on the same artifact:
```bash
--releasearts '[{"displayIdentifier":"build-sbom","type":"BOM","bomFormat":"CYCLONEDX","storedIn":"REARM","filePath":"./sbom.json","tags":[{"key":"COVERAGE_TYPE","value":"DEV"},{"key":"COVERAGE_TYPE","value":"BUILD_TIME"}]}]'
```

Sample command using VCS-based component resolution:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addrelease    \
    -i organization_wide_rw_api_id    \
    -k organization_wide_rw_api_key    \
    --vcsuri github.com/myorg/myapp    \
    -b main    \
    -v 1.0.0    \
    --commit abc123def456
```

This approach identifies the component by VCS URI instead of component UUID, eliminating the need to track UUIDs in CI/CD workflows. For monorepos with multiple components in one repository, add `--repo-path` to specify the subdirectory (e.g., `--repo-path frontend`).

Flags stand for:

- **addrelease** - command that denotes we are sending Release Metadata of a Component to ReARM.
- **-i** - flag for component api id or organization-wide read-write api id (required).
- **-k** - flag for component api key or organization-wide read-write api key (required).
- **-b** - flag to denote branch (required). If branch is not recorded yet, ReARM will attempt to create it.
- **-v** - version (required). Note that ReARM will reject the call if a release with this exact version is already present for this component.
- **endpoint** - flag to denote test endpoint URI (optional). This would be useful for systems where every release gets test URI.
- **component** - flag to denote component uuid or name (optional). Required if organization-wide read-write key is used, ignored if component specific api key is used. A name must be unique among the active components and products of the organization. With `--createcomponent`, a name no component carries yet creates the component under that name. With `--vcsuri`, a name must be the name of a component of that repository.
- **vcsuri** - flag to denote vcs uri (optional). Currently this flag is needed if we want to set a commit for the release. However, soon it will be needed only if the vcs uri is not yet set for the component.
- **commit** - flag to denote vcs commit id or hash (optional). This is needed to provide source code entry metadata into the release.
- **commitmessage** - flag to denote vcs commit subject (optional). Alongside *commit* flag this would be used to provide source code entry metadata into the release.
- **commits** - flag to provide base64-encoded list of commits in the format *git log --date=iso-strict --pretty='%H|||%ad|||%s|||%an|||%ae' | base64 -w 0* (optional). If *commit* flag is not set, top commit will be used as commit bound to release. Mutually exclusive with *--commitsfile*.
- **commitsfile** - path to a file containing the same base64-encoded commits payload as *--commits* (optional). Useful in CI environments where the shell's maximum argument length would be exceeded by passing the full string on the command line. Mutually exclusive with *--commits*.
- **scearts** - flag to denote metadata Artifacts set on Source Code Entry - or commit (optional). Expects JSON Array representation, with Keys for each object: type, bomFormat, filePath. Sample entry:
```json
[{"bomFormat": "CYCLONEDX","type": "BOM","filePath": "./fs.cdx.bom.json"}]
```
- **releasearts** - flag to denote metadata Artifacts attached directly to the release (optional). Expects JSON Array representation, with Keys for each object: displayIdentifier, type, storedIn, filePath (or downloadLinks for external storage). Sample entry for internal storage:
```json
[{"displayIdentifier": "release-notes-v1.0.0","type": "RELEASE_NOTES","storedIn": "REARM","filePath": "./release-notes.md"}]
```
Sample entry for external storage:
```json
[{"displayIdentifier": "release-notes-v1.0.0","type": "RELEASE_NOTES","storedIn": "EXTERNALLY","downloadLinks": [{"uri": "https://docs.example.com/releases/v1.0.0","content": "Release Notes"}]}]
```
- **date** - flag to denote date time with timezone when commit was made, iso strict formatting with timezone is required, i.e. for git use git log --date=iso-strict (optional, required if commit is present).
- **vcstag** - flag to denote vcs tag (optional). This is needed to include vcs tag into commit, if present.
- **lifecycle** - flag to denote release lifecycle (optional). Set to 'REJECTED' for failed releases, otherwise 'DRAFT' is used, may be also set to 'ASSEMBLED'.
- **odelid** - flag to denote output deliverable identifier (optional). This is required to add output deliverable metadata into release.
- **odelbuildid** - flag to denote output deliverable build id (optional). This flag is optional and may be used to indicate build system id of the release (i.e., this could be circleci build number).
- **odelbuilduri** - flag to denote output deliverable build uri (optional). This flag is optional and is used to denote the uri for where the build takes place.
- **odelcimeta** - flag to denote output deliverable CI metadata (optional). This flag is optional and like odelbuildid may be used to indicate build system metadata in free form.
- **odeltype** - flag to denote output deliverable type (optional). Types are based on [CycloneDX 1.6 spec](https://github.com/CycloneDX/specification/blob/master/schema/bom-1.6.schema.json) - refer to lines 836-850 in the spec. Supported values (case-insensitive): Application, Framework, Library, Container, Platform, Operatine-system, Device, Device-driver, Firmware, File, Machine-learning-model, Data, Cryptographic-asset.
- **--odelidentifiers** - Deliverable Identifiers (i.e. PURL) IdentifierType-Value Pairs (multiple allowed, separate several IdentifierType-Value pairs for one Deliverable with commas, and seprate IdentifierType-Value in a pair with colon, e.g. --odelidentifiers "PURL:somepurl,TEI:sometei")
- **datestart** - flag to denote output deliverable build start date and time, must conform to ISO strict date (in bash, use *date -Iseconds*, if used there must be one datestart flag entry per deliverable, optional).
- **dateend** - flag to denote output deliverable build end date and time, must conform to ISO strict date (in bash, use *date -Iseconds*, if used there must be one datestart flag entry per deliverable, optional).
- **odelpublisher** - flag to denote output deliverable publisher (if used there must be one publisher flag entry per deliverable, optional).
- **odeldigests** - flag to denote output deliverable digests (optional). By convention, digests must be prefixed with type followed by colon and then actual digest hash, i.e. *sha256:4e8b31b19ef16731a6f82410f9fb929da692aa97b71faeb1596c55fbf663dcdd* - here type is *sha256* and digest is *4e8b31b19ef16731a6f82410f9fb929da692aa97b71faeb1596c55fbf663dcdd*. Multiple digests are supported and must be comma separated. I.e.:

```bash
--odeldigests sha256:4e8b31b19ef16731a6f82410f9fb929da692aa97b71faeb1596c55fbf663dcdd,sha1:fe4165996a41501715ea0662b6a906b55e34a2a1
```
- **odelartsjson** - flag to denote metadata Artifacts set on Output Deliverable(optional). Format is similar to *scearts* - expects JSON Array representation, with Keys for each object: type, bomFormat, filePath
- **--repo-path** - Repository path for monorepo components (optional).
- **--releasearts** - Release Artifacts json array (optional).
- **--odelgroup** - Deliverable group (multiple allowed, optional).
- **--odelpackage** - Deliverable package type (multiple allowed, optional).
- **--osarr** - Deliverable supported OS array (multiple allowed, use comma seprated values for each deliverable, optional).
- **--cpuarr** - Deliverable supported CPU array (multiple allowed, use comma seprated values for each deliverable, optional).
- **--odelversion** - Deliverable version, if different from release (multiple allowed, optional).
- **--tagsarr** - Deliverable Tag Key-Value Pairs (multiple allowed, separate several tag key-value pairs for one Deliverable with commas, and seprate key-value in a pair with colon, optional).
- **--stripbom** - flag to toggle stripping of bom metadata for hash comparison (optional). Default is true. Supported values: true|false.
- **--createcomponent** - flag to create component if it doesn't exist (optional). Looked up by `--component` when that is a name, otherwise by `--vcsuri` (and optionally `--repo-path`). Needs `--vcsuri` and a key that may create components. **Requires organization-wide read-write API key.** When set and the component doesn't exist, it will be automatically created.
- **--createcomponent-version-schema** - version schema for the new component (optional). Only used with `--createcomponent`. Supported values: semver, calver_reliza, calver_ubuntu, calver_yy_mm, calver_yyyy_mm, calver_yy_0m, calver_yyyy_0m, custom based on options in Reliza Versioning (see [here](https://github.com/relizaio/versioning?tab=readme-ov-file#25-known-version-elements)). **Requires organization-wide read-write API key.**
- **--createcomponent-branch-version-schema** - feature branch version schema for the new component (optional). Only used with `--createcomponent`. Same supported values as `--createcomponent-version-schema`. **Requires organization-wide read-write API key.**
- **--createcomponent-name** - display name for the new component (optional). Only used with `--createcomponent`, when `--component` is not a name. If not set, ReARM will derive the name from the VCS URI. With a name in `--component` leave it out: that name is used, and a different value here is refused. **Requires organization-wide read-write API key.**
- **--perspective** - perspective UUID (optional). When supplied together with `--createcomponent` and the component does not yet exist, the auto-created component is assigned to this perspective. Requires a FREEFORM API key with WRITE permission on the perspective (or a broader scope that covers it). Ignored when the component already exists. FREEFORM keys may also be used without `--perspective` to reach existing components whose scope (organization, perspective, or component) is covered by the key's permissions.
- **--vcs-display-name** - Display name for VCS repository (optional, used when auto-creating VCS - if not set when auto-creating VCS would resolve to ReARM defaults).
- **vcstype** - flag to denote vcs type (optional). Supported values: git, svn, mercurial. This flag is needed if we want to set a commit for the release only if the vcs uri is not yet set for the component and we're creating a new component with new vcs uri.
- **--rebuild** - flag to allow rebuilding release on repeated CI reruns (optional). Default is false. When set to true, if a release with the same version already exists, it will be rebuilt instead of rejected.
- **--pr-identity** - SCM-side identity of the PR / MR / change-list (optional, string). GitHub PR number (`"42"`), GitLab MR iid, or Gerrit change-id all work. When set, addrelease also upserts a first-class PullRequest entity in ReARM keyed by `(target VCS, identity)` and advances its head to the just-created release's source code entry. `-b` should be the PR head branch (e.g. `github.head_ref`), not the synthetic merge ref.
- **--pr-state** - PR state (optional, required when `--pr-identity` is set). Supported values: `OPEN`, `CLOSED`, `MERGED`.
- **--pr-title** - PR title (optional).
- **--pr-source-branch-name** - source branch name (optional, the branch the PR is being merged from).
- **--pr-target-branch-name** - target branch name (optional, the branch the PR is being merged into, e.g. `main`).
- **--pr-endpoint** - URL of the PR in the upstream SCM (optional).

Note that multiple deliverables per release are supported. In which case deliverable specific flags (odelid, odelbuildid, odelbuilduri, odelcimeta, odeltype, odeldigests, odelartsjson must be repeated for each deliverable).

**Compressed uploads:**

Every command that uploads artifact files (`addrelease`, `addreleases`, `addartifact`, `addodeliverable`, `getversion` with artifacts, `agent session add-artifact`, and the reports of `agent session open` and `agent session close`) compresses large text files automatically:

- A file is sent gzip-compressed when its last extension (any case) is one of `json`, `xml`, `txt`, `md`, `yaml`, `yml`, `csv`, `tsv`, `sarif`, `spdx`, `rdf`, `html`, `htm`, `log`, `jsonl`, `ndjson`, `svg` (so `bom.cdx.json` qualifies), it is at least 102400 bytes (100 KB), and compressing makes it smaller. Every other file, a file without an extension and an already compressed file such as `sbom.json.gz` are sent as they are.
- It happens only when the ReARM server supports compressed uploads; the CLI reads that from the server's public schema once per run. Against a server that does not, every file is sent as it is and the upload works as before.
- The server unpacks the files before anything reads them: the stored file, its name and its digests are those of the original file.
- The server's upload limit applies to the unpacked size of the files of one request, so compression makes the transfer smaller but does not let larger files in. A request refused for that reason names the unpacked size in its message.
- To switch compression off, use any of `--upload-compression off`, the environment variable `REARM_UPLOAD_COMPRESSION=off`, or the key `upload-compression: off` in a YAML config file (`--config`). The default is `auto`; any other value is refused before anything is sent.
- With `--debug true` the CLI prints one line per file on stderr, for example `upload compression: bom.json 307200 -> 21934 bytes (gzip)` or `upload compression: logo.png 52113 bytes sent as is (format not compressed)`.

For sample of how to use workflow in CI, refer to the ReARM Add Release GitHub Action [here](https://github.com/relizaio/rearm-add-release).

## 3a. Use Case: Check If Deliverable Hash Already Present In Some Release
This is particularly useful for monorepos to see if there was a change in sub-component or not. We supply a deliverable hash to ReARM - and if it's present already, we get release details as a CycloneDX 1.6 BOM string; if not - we get an empty json response {}. Search space is scoped to a single component which is defined by API Id and API Key.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    checkhash    \
    -i component_or_org_wide_api_id    \
    -k component_or_org_wide_api_key    \
    --hash sha256:hash
```

Flags stand for:

- **checkhash** - command that denotes we are checking artifact hash.
- **-i** - flag for component api id (required).
- **-k** - flag for component api key (required).
- **--hash** - flag to denote actual hash (required). By convention, hash must include hashing algorithm as its first part, i.e. sha256: or sha512:
- **--component** - flag to denote UUID of specific Component, UUID must be obtained from ReARM (required if org-wide or user api key is used).

## 3b. Use Case: Get Release By Version

This command outputs the OBOM of an exact release version of a component or product: the release plus every dependency release unwound, with deliverables, as a CycloneDX 1.6 JSON string. It prints `{}` when the version does not exist. Lifecycle and approvals are not consulted: the named version is returned as is. For "latest release matching gates" see `getlatestrelease` below.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    releasebyversion    \
    -i component_or_org_wide_api_id    \
    -k component_or_org_wide_api_key    \
    --component component_uuid    \
    --version 1.0.0
```

Flags stand for:

- **releasebyversion** - command that denotes we are retrieving release by version.
- **-i** - flag for api id (required).
- **-k** - flag for api key (required).
- **--component** - UUID of the Component or Product, or its name. A name is matched case-insensitively against the active components and products of the key's organization and must match exactly one; otherwise the command errors (required).
- **--version** - exact version of the release whose OBOM to output (required).

## 3c. Use Case: Export or Score the Merged Release SBOM

`exportreleasebom` writes the merged CycloneDX SBOM of a release that the Export Release BOM dialog of the ReARM UI downloads; for a product release that is the product SBOM. The defaults are the dialog's: top-level dependencies only, flat structure, SBOMs of every kind, development, test and build-time SBOMs left out, support and internal metadata off. The document goes to stdout byte for byte and nothing else does (debug lines and errors go to stderr), so it can be piped; or to `--outfile`. For a JSON export from a server that signs exports, one line on stderr says whether the document is signed: `signed with organization key <keyId>` (the server's stamp, and the document's root signature names that key), `not signed: <reason>` (for example `not signed: no organization SBOM signing key is configured (Organization settings, SBOM export signing)`), or `signing record inconsistent: <what is missing>` when the stamp and the root signature disagree; verify the signature with `rearm bomutils verify-signature` (see [Verify an SBOM signature](docs/bomutils.md#96-verify-an-sbom-signature)). Every export stores the merged BOM in ReARM's cache, as the UI export does. It works with an API key (`-i`/`-k`) and with a browser-login session (`rearm login`, `--auth session`); the key, or the person and key of the session, needs the Artifact Download permission on the release.

Sample commands:

```bash
rearm exportreleasebom -i api_id -k api_key -u https://rearm.example.com \
    --releaseid release_uuid --outfile product.cdx.json

rearm exportreleasebom --component my-product --version 1.2.3 | rearm bomutils score --profile cisa-2026
```

Flags stand for:

- **--releaseid** - UUID of the release. Name the release either by `--releaseid` or by `--component` and `--version`.
- **--component** - UUID of the component or product, or its name when it is unique in the key's organization (with `--version`).
- **--version** - exact version of the release on `--component`.
- **--tldonly** - top-level dependencies only (default `true`; `--tldonly=false` carries transitive components).
- **--ignoredev** - leave development dependencies out (default `false`).
- **--structure** - `FLAT` (default) or `HIERARCHICAL`.
- **--belongsto** - only SBOMs that belong to `DELIVERABLE`, `RELEASE` or `SCE` (default: all).
- **--excludecoveragetypes** - SBOM coverage types to leave out, comma-separated or repeated: `DEV`, `TEST`, `BUILD_TIME` (default all three, as the dialog); `none` leaves nothing out.
- **--excludefilecomponents** - leave components of type file out of the merged BOM (default `false`).
- **--includedevclassified** - include components the organization classified Dev; they are left out by default (default `false`).
- **--mediatype** - `JSON` (default), `CSV` or `EXCEL`. `EXCEL` needs `--outfile`.
- **--includesupportmetadata** - include the support-status metadata (default `false`); refused where the organization does not disclose it.
- **--includeinternalmetadata** - include ReARM's internal metadata (default `false`).
- **--outfile** - write the document to this file (parent directories are created) and print its path, instead of writing the document to stdout.

`scorereleasebom` scores the same merged SBOM on the server and writes the report JSON, the same report as `rearm bomutils score --format json` (see [Score an SBOM](docs/bomutils.md#95-score-an-sbom-against-cisa-ntia-and-fda-minimum-elements)), to stdout, without downloading the document. It takes the release and merge flags above (not `--mediatype`, `--outfile` or the metadata flags) and **--profile** (required, repeatable: `cisa-2026`, `ntia-2021`, `fda-premarket`; on an older server that refuses `fda-premarket`, use `fda`). It exits 0 whenever a report came back, ready or not; a refused score prints `Error: score refused: <reason>: <message>` and exits 1.

```bash
rearm scorereleasebom --releaseid release_uuid --profile cisa-2026 --profile fda-premarket
```

Support metadata: `scorereleasebom` scores the document the organization's default gives (as the Score button of the UI does), while `exportreleasebom` leaves support metadata out unless `--includesupportmetadata` is passed. In an organization that discloses support metadata the two can therefore differ on the support checks of the `fda-premarket` profile.

Errors (an unknown release or version, a missing permission, a bad flag value) print one `Error:` line on stderr and exit 1.

## 3d. Use Case: Get Release By Commit

This command outputs the OBOM of the release of a component or product that was built from a given head commit: the release plus every dependency release unwound, with deliverables, as a CycloneDX 1.6 JSON string. The commit is matched whole, exactly as it was recorded by `addrelease --commit` (no short sha, tag or branch; a short sha prints `{}`). It prints `{}` when no release of the component has that head commit. When several releases share the head commit (rebuilds), the newest by creation date is returned. Lifecycle and approvals are not consulted. It needs a ReARM server that serves `getReleaseByCommitProgrammatic`; on an older server the command prints `Error: Validation error (FieldUndefined@[getReleaseByCommitProgrammatic]) ...` and exits 1: upgrade the server.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    releasebycommit    \
    -i component_or_org_wide_api_id    \
    -k component_or_org_wide_api_key    \
    --component component_uuid    \
    --commit 1f2e3d4c5b6a79880716253443526170f1e2d3c4
```

Flags stand for:

- **releasebycommit** - command that denotes we are retrieving release by head commit.
- **-i** - flag for api id (required).
- **-k** - flag for api key (required).
- **--component** - UUID of the Component or Product, or its name. A name is matched case-insensitively against the active components and products of the key's organization and must match exactly one; otherwise the command errors (required).
- **--commit** - head commit of the release whose OBOM to output, the whole sha as recorded (required).

## 4. Use Case: Request Latest Release Per Component Or Product

This use case is when ReARM is queried either by CI or CD environment or by integration instance to check latest release version available per specific Component or Product.

By default, the command returns the latest release as a JSON object. Use the `--cdx` flag to return the release as a CycloneDX 1.6 BOM string instead.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    getlatestrelease    \
    -i api_id    \
    -k api_key    \
    --component b4534a29-3309-4074-8a3a-34c92e1a168b    \
    --branch main
```

Flags stand for:

- **getlatestrelease** - command that denotes we are requesting latest release data for Component or Product from ReARM
- **-i** - flag for api id which can be either api id for this component or organization-wide read API (required).
- **-k** - flag for api key which can be either api key for this component or organization-wide read API (required).
- **--component** - UUID of the Component or Product, or its name when it is unique among the active components and products of the key's organization (matched case-insensitively; an unknown or ambiguous name errors). Optional if a component API key is used; either this or the combination of vcsuri and repo-path must be set.
- **vcsuri** - flag to denote uri of vcs repository for the component (used if component API key is not used and explicit component UUID is not provided).
- **--repo-path** - Repository path for monorepo components (optional, used in combination with vcsuri for component resolution).
- **--product** - flag to denote UUID of Product which packages Component or Product for which we inquiry about its version via --component flag, UUID must be obtained from [ReARM](https://relizahub.com) (optional).
- **--branch** - name of the chosen Component's branch -- or, for a Product, its Feature Set (a Product's Feature Set is the product-level equivalent of a Component branch). Required for Components; for a Product it defaults to the base Feature Set when omitted.
- **--env** - only consider releases approved for this environment: one of DEV, BUILD, TEST, SIT, UAT, PAT, STAGING, PRODUCTION (optional). Orthogonal to `--lifecycle` and the approval-entry conditions: each filter you pass is applied on top of the others. A release is approved for an environment when an approval policy's `ADD_APPROVED_ENVIRONMENT` trigger fired for it or an admin set it on the release page. **Environment approvals are add-only**: a later disapproval does not revoke them, so combine with `--approvalentry` / `--approvalstate` when the current approval state matters. With `--cdx` this returns the OBOM of that release, the ReARM equivalent of the old Reliza Hub `exportbundle --env`.
- **--lifecycle** - Lifecycle of the last known release to return, default is 'ASSEMBLED' (optional, can be - [CANCELLED, REJECTED, PENDING, DRAFT, ASSEMBLED, GENERAL_AVAILABILITY, END_OF_SUPPORT]). Will include all higher level lifecycles, i.e. if set to CANCELLED, will return releases in any lifecycle.
- **--operator** - Match operator for a list of approvals, 'AND' or 'OR', default is 'AND' (optional).
- **--approvalentry** - Approval entry names or IDs (optional, multiple allowed).
- **--approvalstate** - Approval states corresponding to approval entries, can be 'APPROVED', 'DISAPPROVED' or 'UNSET' (optional, multiple allowed, required if approval entries are present).
- **--instance** - Instance ID for which to check release (optional).
- **--namespace** - Namespace within instance for which to check release, only matters if instance is supplied (optional).
- **--tagkey** - Tag key to use for picking artifact (optional).
- **--tagval** - Tag value to use for picking artifact (optional).
- **--uptoversion** - Upper bound version to filter releases (optional). Returns latest release up to this version.
- **--cdx** - Output release in CycloneDX 1.6 format (optional). When set, returns a CycloneDX 1.6 BOM string instead of the default JSON object.

## 5. Use Case: Persist ReARM Credentials in a Config File

This use case is for the case when we want to persist ReARM API Credentials and URL in a config file.

The `login` command saves `API ID`, `API KEY` and `URI` as specified by flags in a config file `.rearm.env` in the home directory for the executing user.

Sample Command:

```bash
docker run --rm \
    -v ~:/home/apprunner \
    registry.relizahub.com/library/rearm-cli \
    login \
    -i api_id \
    -k api_key \
    -u rearm_server_uri
```

Flags stand for:

- **-i** - flag for api id.
- **-k** - flag for api key.
- **-u** - flag for rearm hub uri.

### Browser login

Without `-i` and `-k`, `login` signs in through the browser instead of storing a key secret:

```bash
rearm login -u rearm_server_uri
```

The CLI prints a link (and opens it in the browser where it can), you approve the sign-in in ReARM and choose which key the CLI acts as: a personal key created for this session, one of your existing personal keys, or a Free Form key you hold. The CLI stores only session tokens in `.rearm.env` (mode 0600), never a key secret. Access tokens are refreshed silently; the session slides 30 days on every use and ends 90 days after approval at the latest, so a CLI used at least once a month never asks again.

Several `rearm` processes can share one login safely (long-running `rearm agent wait` loops, hooks, one-off commands). The server ties every access token to the session's current refresh token and replaces that token on each refresh, so the processes take turns: a refresh happens only while holding a lock on `.rearm.env.lock` beside the credentials file, after re-reading the file, and a process that finds a newer token there uses it instead of refreshing. A request refused with 401 is renewed the same way and retried once. `rearm login` and `rearm logout` write under the same lock. The lock file is never deleted and is released when the process exits. Every `rearm` on the host that shares the login must be this version or later: an older one neither locks nor re-reads, and can still invalidate the others' tokens. A session given only through `REARM_REFRESHTOKEN` / `REARM_ACCESSTOKEN` does not use the lock.

The served prompt an agent board sends with every offer is transferred only to a context that does not hold it: `rearm agent wait`, `rearm agent task next` and `rearm agent board coordinate` print it in full with its version (`promptByVersion.version`, 64 hex), and a caller that passes that version back with `--prompt-version <hex>` (repeatable) is answered `status: UNCHANGED` without the text when nothing changed; `rearm agent task assign` and `task brief` take the same flag. The CLI records nothing: the context that read the text passes its version, and a context that did not (a restart, a new conversation) passes nothing and gets the text. `--full-prompt` prints it in full whatever was passed. On a server older than this feature the commands print the prompt every time.

`rearm agent wait --watch` (a worker's wait that also wakes on what happens to its work) wakes only on what is the session's. With `--changes own` (the default) a change to a task the session signed off on wakes it only when the task now sits with one of the session's roles (and no other session holds it), or when a rejection or return of the session's own output parked the task (AWAITING_COORDINATOR, ON_HOLD; printed as `"yourOutput": true`); `--changes all` wakes on every change as before, `--changes none` on none. A question wakes only the session that answers it: the one holding the task, else the newest to sign off on it as the answering role while that session is open (every session of the role when none did or it closed). An offer the session was already woken on does not wake it again within `--repeat-offer-after` (default 30m; 0 wakes every time) while the session holds every task it held then (and held at least one); a re-queue, a new round, or one of its hops ending wakes it at once. ALERT, PAUSED and RESUMED events still wake every worker. `rearm agent wait --help` has the details.

Related commands:

- `rearm whoami` - shows which key the CLI acts as and when the session ends.
- `rearm logout` - revokes the session in ReARM (a key created for the session is deleted) and clears the credentials file.

Explicit `-i`/`-k` flags or `REARM_APIKEY` in the environment take precedence over a stored session; `--auth` (or `REARM_AUTH`) with `key`, `session` or `github-oidc` picks a mode explicitly.

### GitHub Actions identity token

In a GitHub Actions job the CLI can authenticate with the identity token GitHub issues to the job, when a ReARM organization admin has added a trust rule for the repository (Organization Settings, Programmatic Access, Federated Identities). No key and no secret are stored anywhere:

```yaml
permissions:
  id-token: write
  contents: read
steps:
  - run: rearm getversion --vcsuri "https://github.com/${{ github.repository }}" -b "${{ github.ref_name }}" -u https://rearm_server_uri
    env:
      REARM_AUTH: github-oidc
```

The CLI requests the identity token with the ReARM URL as audience, exchanges it at the ReARM token endpoint and uses the resulting one-hour access token; it does this again on its own when needed. With no other credentials present in a job that has `id-token: write`, the mode is picked automatically. Pass `--org <organization uuid>` (or `REARM_ORG`) only when several organizations trust the same repository. `rearm whoami --auth github-oidc` shows which key and repository the job acts as; a refused exchange prints ReARM's answer. When several organizations match, or the repository was renamed since it was pinned, the answer says so; every exchange that no trust rule admits (an unknown issuer, an identity token that does not verify, no rule matching the repository) gets one answer, `assertion not accepted`, and the cause is in the ReARM server log (ReARM Community Edition names it in the answer).

## 6. Use Case: Create New Component in ReARM

This use case creates a new component for our organization. API key must be generated prior to using.

Sample command to create component:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    createcomponent    \
    -i org_api_id    \
    -k org_api_key    \
    --name componentname    \
    --type component    \
    --versionschema semver    \
    --featurebranchversioning Branch.Micro    \
    --vcsuri github.com/registry.relizahub.com/library/rearm-cli
```

Sample command for monorepo component:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    createcomponent    \
    -i org_api_id    \
    -k org_api_key    \
    --name myapp-frontend    \
    --type component    \
    --versionschema semver    \
    --vcsuri github.com/myorg/myrepo    \
    --repo-path frontend
```

**(!) Important: Version Schema Requirement**

The `--versionschema` flag is **critical** for components created via API. Without it:
- `getversion` command will fail with "missing version schema configuration" error
- Version generation will not work
- Component will need manual update via UI

**Always include**: `--versionschema semver` when creating components.

Flags stand for:

- **createcomponent** - command that denotes we are creating a new component for our organization. Note that a vcs repository must either already exist or be created during this call.
- **-i** - flag for org api id (required).
- **-k** - flag for org api key (required).
- **name** - flag to denote component name (required).
- **type** - flag to denote component type (required). Supported values: component, product.
- **defaultbranch** - flag to denote default branch name (optional, if not set "main" will be used). Available names are either main or master.
- **versionschema** - flag to denote version schema (optional, if not set "semver" will be used). [Available version schemas](https://github.com/relizaio/versioning).
- **featurebranchversioning** - flag to denote feature branch version schema (optional, if not set "Branch.Micro will be used).
- **vcsuuid** - flag to denote uuid of vcs repository for the component (for existing repositories, either this flag or vcsuri are required).
- **vcsuri** - flag to denote uri of vcs repository for the component, if existing repository with uri does not exist and vcsname and vcstype are not set, ReARM will attempt to autoparse github, gitlab, and bitbucket uri's.
- **vcsname** - flag to denote name of vcs repository to create for component (required if ReARM cannot parse uri).
- **vcstype** - flag to denote type of vcs to create for component. Supported values: git, svn, mercurial (required if ReARM cannot parse uri).
- **includeapi** - boolean flag to return component api key and id of newly created component (optional). Default is false.
- **--repo-path** - Repository path for monorepo components (optional).
- **--perspective** - perspective UUID (optional). When supplied, the component is atomically created and assigned to the given perspective via the `createComponentInPerspectiveProgrammatic` mutation. **Requires a FREEFORM API key with WRITE permission on the perspective (or a broader scope that covers it)** — organization-wide keys are not sufficient for this path.

Sample command to create a component directly under a perspective:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    createcomponent    \
    -i freeform_api_id    \
    -k freeform_api_key    \
    --name myapp    \
    --type component    \
    --versionschema semver    \
    --vcsuri github.com/myorg/myapp    \
    --perspective 4b272da8-2fea-4f13-a6a4-8e6e746c6e86
```

## 6a. Use Case: Medical device setup as code

The Medical device setup of a component or product (device class, issuing agency, UDI-bearing, the GUDID defaults, the device support window and, on a product with ReARM Pro, the FDA premarket answer with its SBOM recipe) can be kept in a CATALOG file next to your code and applied with the CLI, or set with flags. The file needs an API key with CONFIGURATION_WRITE on the organization; the FDA premarket answer also needs the gates the Medical device tab needs.

Example file (`catalog.yaml`):

```yaml
# yaml-language-server: $schema=https://docs.rearmhq.com/schemas/declarative/catalog.v1.schema.json
kind: CATALOG
version: 1
components:
  - name: Infusion Pump
    type: PRODUCT
    deviceClass: MEDICAL_UNTRACKED
    medicalDevice:
      issuingAgency: GS1
      udiBearing: true
      gudidDefaults: { brandName: Acme Pump, companyName: Acme Medical, gmdnCode: "12345" }
      deviceSupportWindow: { eos: "2034-12-31", eol: "2031-06-30" }
      fdaPremarket: ENABLED
```

Commands:

- `rearm catalog apply -f catalog.yaml [--dry-run] [--no-source]` - applies a CATALOG file. The file is decoded strictly first: a key the file format does not have (a misspelt `issuingAgncy:`, say) prints the error and exits 1, and nothing is sent. Each entry applies on its own; an entry that fails is one ERROR line, and the command exits 1 when the result holds an error, dry run or not.
- `rearm catalog export [--component <name> ...] [-o catalog.yaml]` - writes the CATALOG file, `medicalDevice` included, so it applies again unchanged.
- `rearm medicaldevice set --component <name> [flags]` - sets the setup of one component or product through a one-entry, non-authoritative CATALOG apply. Flags: `--type COMPONENT|PRODUCT` (create the component when it does not exist), `--device-class NONE|MEDICAL_UNTRACKED|MEDICAL_TRACKED`, `--issuing-agency GS1|HIBCC|ICCBBA`, `--udi-bearing=true|false`, `--brand-name`, `--company-name`, `--gmdn-code`, `--end-of-support YYYY-MM-DD`, `--end-of-life YYYY-MM-DD`, `--clear-support-window`, `--fda-premarket ENABLED|DISABLED`, `--sbom-recipe <name>`, `--dry-run`. The profile is declared whole, so the command first exports the entry and fills every profile field you do not pass from it: `--gmdn-code X` alone changes only the GMDN code. An FDA premarket answer equal to the stored one changes nothing; to complete pending organization steps, use the Medical device tab.
- `rearm spec schema --kind CATALOG` - prints the JSON Schema of the file, the one published at the `$id` URL above.
- `rearm createcomponent ... --device-class MEDICAL_UNTRACKED --issuing-agency GS1 --udi-bearing=true --brand-name <b> --company-name <c> --gmdn-code <g>` - creates a component with its device class and medical profile. The profile flags need `--device-class MEDICAL_UNTRACKED` or `MEDICAL_TRACKED`. The device support window and the FDA premarket answer are set with `rearm medicaldevice set` or a CATALOG file.

`addrelease --gudid-record` is decoded strictly too: an unknown key or a wrong type prints `Error parsing --gudid-record JSON: ...` and exits 1 before the release is built.

## 7. Use Case: Synchronize Live Git Branches with ReARM

Sends a list of Live Git branches to ReARM. Non-live branches present on ReARM will be archived.

Sample command using component UUID:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    syncbranches \
    -i api_id \ 
    -k api_key    \
    --component component_uuid    \
    --livebranches $(git branch -r --format="%(refname)" | base64 -w 0)
```

Sample command using VCS-based component resolution:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    syncbranches \
    -i organization_wide_rw_api_id    \
    -k organization_wide_rw_api_key    \
    --vcsuri github.com/myorg/myrepo    \
    --repo-path frontend    \
    --livebranches $(git branch -r --format="%(refname)" | base64 -w 0)
```

Flags stand for:
- **--component** - flag to specify component uuid, which can be obtained from the component settings on ReARM UI, or the component name (either this flag, vcsuri, or component's API key must be used).
- **--vcsuri** - URI of VCS repository for VCS-based component resolution (optional, alternative to component UUID).
- **--repo-path** - Repository path for monorepo components (optional, use with vcsuri when multiple components share one repository).
- **--livebranches** - base64'd list of git branches, for local branches use `git branch --format=\"%(refname)\" | base64 -w 0` to obtain, for remote branches use `git branch -r --format=\"%(refname)\" | base64 -w 0`. Choose between local and remote branches based on your CI context. Mutually exclusive with *--livebranchesfile*.
- **--livebranchesfile** - path to a file containing the same base64-encoded live branches payload as *--livebranches*. Useful for repositories with many branches where the shell's maximum argument length would be exceeded. Mutually exclusive with *--livebranches*. Example: `git branch -r --format="%(refname)" | base64 -w 0 > branches.b64` then `--livebranchesfile branches.b64`.


## 7a. Use Case: Synchronize GitHub Custom Properties with ReARM

`rearm syncgithubproperties` reads the custom property values of every repository of one GitHub organization
(`GET /orgs/{org}/properties/values`) and replaces each registered repository's ORG_SYNC property set in ReARM, which
property patterns read. Run it from one scheduled job per GitHub organization. Each run lists, and counts for the
guard, only the ORG_SYNC sets stored under its own host and organization, `<host>/<org>/` (any letter case, with or
without `https://` or `http://`); the sets stored under another organization or host are left to that organization's
job: a stderr line counts them and the JSON lists them in `otherUnlistedVcsUris`.

What it does, in order:
1. reads every page of the organization's property values from GitHub; any failure of the read sends nothing to ReARM;
2. sends every repository of the read as a dry run, in pages of 50, and lists the repositories that hold an ORG_SYNC
   set in ReARM but were not in the read;
3. applies the mass-clear guard to the whole run (below);
4. sends the same pages for real, unless `--dry-run` is given.

A repository with no property value is sent with none, which clears its ORG_SYNC set. A repository in GitHub that is
not registered in ReARM is reported and nothing is created. A repository that holds an ORG_SYNC set in ReARM under
`<host>/<org>/` and is missing from the read (deleted, renamed, transferred, or not visible to the token) is never
changed: it is listed so an organization admin can clear it in ReARM. A repository transferred to another organization
keeps the uri ReARM stored, so the job of the organization it left lists it.

**The GitHub token** is read from the environment variable `GITHUB_TOKEN` only, never from a flag or a config file. A
fine-grained token needs the organization permission **Custom properties: read** and nothing else. The token is sent
only to the origin of `--github-api-url`, over https, and no redirect is followed.

**The ReARM key** needs organization-wide write: an ORGANIZATION_RW key, or a FREEFORM or USER key with READ_WRITE or
ADMIN on the organization. A GitHub Actions identity (`--auth github-oidc`) is refused. Keep that key to this one sync
job: anything that holds it writes the ORG_SYNC source that property patterns trust. Give the API key secret in the
environment variable `REARM_APIKEY` (or `REARM_API_KEY`) or a config file, never with `-k`/`--apikey`: this command
refuses a key secret on its command line, which process lists and CI logs show. The key id may be given with `-i`.

**The guard.** A run that would clear more than 10 ORG_SYNC sets, or more than 20% of those stored under `<host>/<org>/`
(`githubOrgSets`: the organization's sets less those listed under another organization or host), is refused
before anything is written, and so is an `--include-key` that matches no property of the read. `--allow-mass-clear`
sends it anyway. The guard counts the whole run, not each page; ReARM checks each page again.

**Run it from a private repository.** The output lists every repository with its properties, and the would-clear and
not-in-the-read lines name repositories. Run the job from a private repository whose run logs only the organization's
admins can read, never from a public one.

Flags (read from the command line only, never from the environment or a config file):
- **--github-org** - the GitHub organization (required).
- **--include-key** - send only the properties whose name matches this glob (repeatable, case-sensitive; default every property). Use it when a repository has more properties than ReARM accepts (200 entries, 100 keys).
- **--dry-run** - write nothing and print what would change; exits as the real run would.
- **--allow-mass-clear** - override the guard and the `--include-key` check.
- **--github-url** - the GitHub web URL the repository URIs are built from (default `https://github.com`); never contacted. On GitHub Enterprise Server pass `$GITHUB_SERVER_URL`.
- **--github-api-url** - the GitHub API URL, https only (default `https://api.github.com` for github.com, otherwise `<github-url>/api/v3`). On GitHub Enterprise Server pass `$GITHUB_API_URL`; for GHE.com data residency `https://api.<subdomain>.ghe.com`. A server whose certificate is not from a public CA is trusted the way every Go program trusts it, through `SSL_CERT_FILE` or `SSL_CERT_DIR`.

Dry-run example. The job sets `GITHUB_TOKEN`, `REARM_APIKEYID` and `REARM_APIKEY` in the environment from its secret
store; never put the token or the key secret on the command line, where process lists, shell history and CI logs show
them:

```bash
rearm syncgithubproperties \
    -u https://rearm.example.com \
    --github-org myorg \
    --dry-run
```

stdout carries one JSON document: the organization, `observedAt`, the result (`OK`, `REFUSED_ENTRIES`,
`MASS_CLEAR_REFUSED` or `FAILED`), the counts, `clearedSets` (cleared by the pages ReARM answered),
`clearedSetsUnknown` (the clears of a failed real page's dry run, which may or may not have happened),
`organizationSets`, `githubOrgSets`, one entry per repository with its properties and outcome (`CHANGED`, `UNCHANGED`,
`SKIPPED_NOT_REGISTERED`, `REFUSED`, `UNKNOWN` or `NOT_SENT`), `unlistedVcsUris` and `otherUnlistedVcsUris`. Every human line goes to stderr, prefixed `syncgithubproperties: `.

Exit codes:
- **0** - every repository was changed, unchanged or is not registered in ReARM;
- **1** - a GitHub or ReARM error, a ReARM server too old for the org-wide sync, or a repository refused, not sent or
  unknown (a real page that fails after it was sent may or may not have been written: its repositories are `UNKNOWN`,
  the pages before it are written and those after it are `NOT_SENT`; running again is safe);
- **2** - the run was refused before anything was sent (a flag, a key secret on the command line, the token, the auth
  mode, the guard or the `--include-key` check).


## 7b. Use Case: Set Repository Properties from CI

`rearm setproperties` replaces the CI property set of one VCS repository in ReARM, from that repository's own pipeline
(Azure DevOps, or a GitHub organization that prefers per-repository writes to the org-wide sync of 7a). Every
component of the repository gets the properties, and property patterns read them. One run sends one call.

**The target** is exactly one of `--vcsuri <uri>` and `--component <uuid>`. ReARM matches the uri; with `--component`
the component's repository is written. `--component` takes a component UUID only, never a name. For a uri that two
repositories match, use `--component`.

**The properties** come from `--property key=value` (repeatable; the value is everything after the first `=`, commas
and further `=` included), or from a file with `--propertiesfile <path>` and `--propertiesformat`, never both:
- `github-rest` - the answer of `GET /repos/{owner}/{repo}/properties/values`, an array of
  `{"property_name": ..., "value": ...}`;
- `github-event` - the object `github.event.repository.custom_properties` of a GitHub Actions event (that object
  alone, not the whole event file).

A string value gives one property, an array one property per element, and a null value or an empty array none. The
format comes only from the flag. A file is read whole before anything is sent: a regular file of at most 1 MiB, UTF-8,
exactly one JSON value. A file that holds `null` (what `toJSON` gives on an event without the object), a GitHub error
answer, a member or property name twice, or a value that is not a string, null or an array of strings is refused, and
nothing is sent: a failed read never turns into an empty set.

**Prefer github-rest.** A github-event file is the snapshot of the event that started the run, and GitHub replays it
unchanged when a run is re-run, so an old set would be written as new. Use github-event only on a run's first attempt.
On a re-run (`GITHUB_RUN_ATTEMPT` above 1) github-event without `--observedat` is refused; use github-rest there, which
reads the properties now. A re-run's own clock is never a correct `--observedat`: the event carries no time, and a
re-run's clock would stamp the old set as fresh again.

**The filter.** `--include-key <glob>` (repeatable, case-sensitive) keeps only the properties whose name matches. A
glob that matches no property of the input prints a warning line and the run goes on, so a repository that lost its
last value can still be cleared; check the warning for typos.

**An empty set** is refused unless `--allow-empty` is given, which clears the repository's set; `--allow-empty` with no
`--property` and no file clears it too.

**observedAt** is when the properties were observed at their source: `--observedat` (RFC 3339, any offset), or by
default the runner's clock when the command starts. ReARM refuses a time more than 5 minutes ahead of its own, and a
time older than the stored set as stale. A runner whose clock is off gets those refusals: synchronize its clock, or pass
`--observedat`.

**The credential** needs write on every component of the repository: an ORGANIZATION_RW key, a COMPONENT key only when
its component is the repository's only one, or a FREEFORM, USER or federated identity with write on each; a repository
with no component takes organization-wide write. Give the API key secret in the environment variable `REARM_APIKEY`
(or `REARM_API_KEY`) or a config file, never with `-k`/`--apikey`: this command refuses a key secret on its command
line, which process lists and CI logs show. The key id may be given with `-i`. A GitHub Actions identity
(`--auth github-oidc`) needs no secret.

**The source** is decided by ReARM and never taken from the command: CI_FEDERATED only for a GitHub Actions identity
that writes its own repository, admitted by a trust rule granting READ_WRITE or more, from the base branch of every
component, outside a pull_request event; CI_KEY for every other write. After a github-oidc write stored as CI_KEY a
line says why.

**Values are printed.** The properties sent appear in the JSON on stdout. Never pass a secret (an Azure DevOps secret
variable, for example) as a property.

Flags (read from the command line only, never from the environment or a config file):
- **--vcsuri** - URI of the VCS repository (or `--component`).
- **--component** - UUID of a component whose repository is written (or `--vcsuri`).
- **--property** - a property as `key=value` (repeatable).
- **--propertiesfile** - a file in the shape `--propertiesformat` names.
- **--propertiesformat** - `github-rest` or `github-event`.
- **--include-key** - send only the properties whose name matches this glob (repeatable; default every property).
- **--allow-empty** - send an empty set, which clears the repository's set.
- **--observedat** - when the properties were observed at their source, RFC 3339 (default now).

GitHub Actions example (reads the properties with the REST API into a github-rest file):

```yaml
- name: Send the repository's custom properties to ReARM
  env:
    GH_TOKEN: ${{ github.token }}
    REARM_APIKEYID: ${{ secrets.REARM_API_ID }}
    REARM_APIKEY: ${{ secrets.REARM_API_KEY }}
  run: |
    printf 'Authorization: Bearer %s\n' "$GH_TOKEN" | curl --fail --silent --show-error \
      -H @- -H "Accept: application/vnd.github+json" \
      "$GITHUB_API_URL/repos/$GITHUB_REPOSITORY/properties/values" > properties.json
    rearm setproperties -u https://rearm.example.com \
      --vcsuri "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY" \
      --propertiesfile properties.json --propertiesformat github-rest \
      --allow-empty
```

The token reaches curl on its standard input (`-H @-`, curl 7.55 or later) from the shell's builtin `printf`, so it is
never on a command line that other processes on the runner can read. `--allow-empty` is given here because the read
succeeded (`curl --fail` stops the step otherwise), so an empty answer means the repository has no property left and
its set should be cleared.

Azure Pipelines example (pipeline variables as properties):

```yaml
- bash: |
    rearm setproperties -u https://rearm.example.com \
      --vcsuri "$REPO_URI" \
      --property "team=$PROP_TEAM" --property "tier=$PROP_TIER"
  displayName: Send the repository's properties to ReARM
  env:
    REPO_URI: $(Build.Repository.Uri)
    PROP_TEAM: $(TEAM)
    PROP_TIER: $(TIER)
    REARM_APIKEYID: $(REARM_API_ID)
    REARM_APIKEY: $(REARM_API_KEY)
```

Azure Pipelines writes a `$(...)` macro into the script text before bash runs, so a value with shell syntax in it
would run as a command. Map every variable through `env:` and use it in the script as a quoted shell variable, as
above; `env:` also passes the secret variable, which Azure never puts into the environment on its own. A variable that
is not defined stays as the literal text `$(TEAM)`, which would be sent as the value: define every variable the step
maps.

stdout carries one JSON document, printed whenever the call was sent: `vcsUri`, `component`, `observedAt`,
`includeKeys`, `allowEmpty`, the `properties` sent, `result` (`OK` or `FAILED`), `error`, and ReARM's `outcome`
(`CHANGED` or `UNCHANGED`), `source` and `repositoryUri`. Every human line goes to stderr, prefixed `setproperties: `.

Exit codes:
- **0** - the set was written (changed or unchanged);
- **1** - ReARM refused the write (not authorized, stale, a cap, a server too old for this command) or could not be
  reached; after a transport error the write may or may not have happened, and running again is safe;
- **2** - the command was refused before anything was sent (a flag, the key secret on the command line, the file, an
  empty set without `--allow-empty`, github-event on a re-run).


## 8. Use Case: Add Outbound Deliverables to Release

This use case adds outbound deliverables to a ReARM Release. Release must be in Pending or Draft lifecycle.

Accepted keys: a component API key (for releases of its own component), an organization read-write key, or a Free Form
key, personal key or GitHub Actions identity (`--auth github-oidc`) that may write the release's component: write
permission on the organization, on a perspective that contains the component, or on the component itself. A permission
on the release or branch alone is not enough. A personal key also needs its owner to hold that permission, and what it
adds is recorded as the owner's. A release whose component the key may not write (a read-only key included), or a
release that is not of the component named with `--component`, gets the answer a release that does not exist gets:
`Release not found. Provide either 'release' UUID or 'component' + 'version'.`
When `--component` names a component the key may not write, the answer is the one a missing component gets:
`Component not found in this organization`. A component API key that names another component, and any other key type
(organization read-only, instance or cluster keys), is refused with `Not authorized`.

Sample command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addodeliverable \
    -i api_id \ 
    -k api_key    \
    --odelid registry.relizahub.com/library/rearm-cli    \
    --odelbuildid 1    \
    --odelcimeta Github Actions    \
    --odeltype CONTAINER    \
    --odeldigests sha256:4e8b31b19ef16731a6f82410f9fb929da692aa97b71faeb1596c55fbf663dcdd
    --releaseid 22a98c21-ab90-4a17-94f5-2dd81be5647b
```

Flags stand for:
- **--component** - Component UUID for this release, required with --version unless a component API key is used (with --releaseid it is optional)
- **--cpuarr** - Array of CPU architectures supported by this Deliverable (optional, multiple allowed)
- **--dateend** - Deliverable Build End date and time (optional, multiple allowed)
- **--datestart** - Deliverable Build Start date and time (optional, multiple allowed)
- **--odelidentifiers** - Deliverable Identifiers (i.e. PURL) IdentifierType-Value Pairs (multiple allowed, separate several IdentifierType-Value pairs for one Deliverable with commas, and seprate IdentifierType-Value in a pair with colon, e.g. --odelidentifiers "PURL:somepurl,TEI:sometei")
- **--odelartsjson** -Deliverable Artifacts json array (optional, multiple allowed, use a json array for each deliverable, similar to add release use case)
- **--odelbuildid** - Deliverable Build ID (optional, multiple allowed)
- **--odelbuilduri** - Deliverable Build URI (multiple allowed)
- **--odelcimeta** - Deliverable CI Meta (multiple allowed)
- **--odeldigests** - Deliverable Digests (multiple allowed, separate several digests for one Deliverable with commas)
- **--odelid** - Deliverable Primary Identifier (multiple allowed)
- **--odelpackage** - Deliverable package type (i.e. Maven) (multiple allowed)
- **--odelpublisher** - Deliverable publisher (multiple allowed)
- **--odelgroup** - Deliverable group (multiple allowed)
- **--odelversion** -  Deliverable version, if different from release (multiple allowed)
- **--osarr** - Deliverable supported OS array (multiple allowed, use comma seprated values for each deliverable)
- **--releaseid** - UUID of release to add deliverable to (either releaseid or component, branch, and version must be set)
- **--tagsarr** - Deliverable Tag Key-Value Pairs (multiple allowed, separate several tag key-value pairs for one Deliverable with commas, and seprate key-value in a pair with colon)
- **--version** - Release version (either releaseid or component, branch, and version must be set)
- **--branch** - Release branch (either releaseid or component, branch, and version must be set)
- **--stripbom** - flag to toggle stripping of bom metadata for hash comparison (optional - can). Default is true. Supported values: true|false.

## 9. Use Case: xBOM Utilities
See [bomutils documentation](docs/bomutils.md)

## 10. Use Case: Finalize Release After CI Completion

The `releasefinalizer` command is used to run a release finalizer, which can be executed after submitting a release or after adding a new deliverable to a release. This command signals the completion of the CI process for a release in ReARM, ensuring all post-release or post-deliverable actions are triggered.

Typical workflow:

Submit a release or add a new deliverable to a release
Run the release finalizer to complete the CI process

Sample command (Docker):
```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    releasefinalizer \
    -i <component_or_org_wide_api_id> \
    -k <component_or_org_wide_api_key> \
    --releaseid <release_uuid>
```

Flags stand for :
- **--releaseid** - UUID of the release to finalize (required)

This command can be integrated into CI/CD workflows to signal the end of the release process, ensuring that all finalization hooks and actions are called in ReARM.

## 11. Use Case: Transparency Exchange API (TEA) Commands
Base Command: `tea`
See [tea documentation](docs/tea.md)

## 12. Use Case: Oolong TEA Server Content Management Commands
Base Command: `oolong`
See [oolong documentation](docs/oolong.md)

## 13. Use Case: VCS-based Component Resolution

ReARM supports identifying components by VCS repository URI in addition to component UUID:

**Traditional (UUID-based):**
```bash
getversion --component "4b272da8-2fea-4f13-a6a4-8e6e746c6e86" -b "main"
```

**VCS-based (Recommended for CI/CD):**
```bash
getversion --vcsuri "github.com/myorg/myapp" -b "main"
```

**Benefits**: Eliminates UUID management, uses repository context already available in CI/CD pipelines.

**For Monorepos**: Add `--repo-path` when multiple components share one repository:
```bash
getversion --vcsuri "github.com/myorg/myrepo" --repo-path "frontend" -b "main"
```

**Several artifacts from one folder**: give each its own component and name it with `--component`:
```bash
getversion --component "myrepo-api" --vcsuri "github.com/myorg/myrepo" --repo-path "." -b "main" --createcomponent --createcomponent-version-schema semver --createcomponent-branch-version-schema Branch.Micro
getversion --component "myrepo-worker" --vcsuri "github.com/myorg/myrepo" --repo-path "." -b "main" --createcomponent --createcomponent-version-schema semver --createcomponent-branch-version-schema Branch.Micro
```
Without `--component`, `--vcsuri` and `--repo-path` name one component only while a single component is bound to that path.

---

### 13.1: Creating Components

**Single Repository:**
```bash
createcomponent --name "myapp" --type "component" \
  --vcsuri "github.com/myorg/myapp" --versionschema "semver"
```

**Monorepo (add --repo-path):**
```bash
createcomponent --name "myapp-frontend" --type "component" \
  --vcsuri "github.com/myorg/myrepo" --repo-path "frontend" --versionschema "semver"
```

**Key Flags:**
- `--vcsuri` - Repository URI for VCS-based resolution
- `--versionschema "semver"` - **Required** for version generation
- `--repo-path` - Optional, only for monorepos

---

### 13.2: Getting Versions

**Single Repository:**
```bash
getversion --vcsuri "github.com/myorg/myapp" -b "main"
```

**Monorepo:**
```bash
getversion --vcsuri "github.com/myorg/myrepo" --repo-path "frontend" -b "main"
```

---

### 13.3: Adding Releases

**Single Repository:**
```bash
addrelease --vcsuri "github.com/myorg/myapp" -b "main" -v "1.0.0"
```

**Monorepo:**
```bash
addrelease --vcsuri "github.com/myorg/myrepo" --repo-path "frontend" -b "main" -v "1.0.0"
```

---

### 13.4: Monorepo Support

For repositories with multiple components, use `--repo-path` to specify the subdirectory:

```bash
--vcsuri "github.com/myorg/myrepo" --repo-path "frontend"
--vcsuri "github.com/myorg/myrepo" --repo-path "backend"
--vcsuri "github.com/myorg/myrepo" --repo-path "services/auth"
```

---

## 14. Use Case: Add Artifacts to Existing Release

This use case adds artifacts to an existing release, deliverable, or source code entry (SCE) after the release has been created. This is useful when artifacts become available after the initial release creation, or when you need to add additional SBOMs, attestations, or other artifacts to existing entities.

**Key Difference from addrelease:**
- `addrelease` creates a new release with artifacts
- `addartifact` adds artifacts to an **existing** release, deliverable, or SCE

### Simple Mode: Add Artifacts to Release

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addartifact    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca    \
    --version 1.0.5    \
    --artifacts '[{
      "filePath": "./release-sbom.json",
      "type": "BOM",
      "bomFormat": "CYCLONEDX",
      "storedIn": "REARM",
      "inventoryTypes": ["SOFTWARE"],
      "displayIdentifier": "release-sbom"
    }]'
```

### Advanced Mode: Add Multiple Artifact Types

Add artifacts to release, deliverable, and SCE in a single command:

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addartifact    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca    \
    --version 1.0.5    \
    --releasearts '[{
      "filePath": "./release-sbom.json",
      "type": "BOM",
      "bomFormat": "CYCLONEDX",
      "storedIn": "REARM",
      "inventoryTypes": ["SOFTWARE"],
      "displayIdentifier": "release-sbom"
    }]'    \
    --deliverablearts '[{
      "deliverable": "035ad637-190b-40ba-a0ac-d7779ccc2c55",
      "artifacts": [{
        "filePath": "./container-sbom.json",
        "type": "BOM",
        "bomFormat": "CYCLONEDX",
        "storedIn": "REARM",
        "inventoryTypes": ["SOFTWARE"],
        "displayIdentifier": "container-sbom"
      }]
    }]'    \
    --scearts '[{
      "sce": "892baa07-2492-4231-b9cc-06e4b5487342",
      "artifacts": [{
        "filePath": "./source-sbom.json",
        "type": "BOM",
        "bomFormat": "CYCLONEDX",
        "storedIn": "REARM",
        "inventoryTypes": ["SOFTWARE"],
        "displayIdentifier": "source-sbom"
      }]
    }]'
```

### Add Artifacts to Deliverable Only

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addartifact    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca    \
    --version 1.0.5    \
    --deliverablearts '[{
      "deliverable": "035ad637-190b-40ba-a0ac-d7779ccc2c55",
      "artifacts": [{
        "filePath": "./attestation.json",
        "type": "ATTESTATION",
        "storedIn": "REARM",
        "displayIdentifier": "build-attestation"
      }]
    }]'
```

### Add Artifacts to Source Code Entry Only

```bash
docker run --rm registry.relizahub.com/library/rearm-cli    \
    addartifact    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca    \
    --version 1.0.5    \
    --scearts '[{
      "sce": "892baa07-2492-4231-b9cc-06e4b5487342",
      "artifacts": [{
        "filePath": "./source-analysis.json",
        "type": "USER_DOCUMENT",
        "storedIn": "REARM",
        "displayIdentifier": "static-analysis-report"
      }]
    }]'
```

### Add a VEX or SAFETY_CONTEXT Document

A VEX (Vulnerability Exploitability eXchange) document or a SAFETY_CONTEXT document (a CycloneDX 2.x JSON snapshot of declared safety levels) is uploaded as a regular artifact with `type` set to `VEX` or `SAFETY_CONTEXT`; the server imports it into the release. The optional `importScope`, `importMode` and `userIssuerClassOverride` fields control the import (see "Import fields" below); omit them to use the defaults (`COMPONENT` scope, `AUTO_ACCEPT` mode).

**Order: SBOM first.** The release's SBOM must be indexed before the import runs. Upload the SBOM in its own `addartifact` (or `addrelease`) call, then the VEX or SAFETY_CONTEXT; an SBOM in the same call does not count. `--wait-for-sbom 10m` retries the upload until the SBOM is indexed (nothing is stored while the server refuses):

```bash
rearm addartifact -i "$REARM_API_ID" -k "$REARM_API_KEY" -u "$REARM_URL" \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca --version 1.0.5 \
    --artifacts '[{"filePath": "./sbom.cdx.json", "type": "BOM", "bomFormat": "CYCLONEDX", "displayIdentifier": "sbom"}]'

rearm addartifact -i "$REARM_API_ID" -k "$REARM_API_KEY" -u "$REARM_URL" \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca --version 1.0.5 \
    --wait-for-sbom 10m \
    --artifacts '[{"filePath": "./vendor-vex.cdx.json", "type": "VEX", "displayIdentifier": "vendor-vex", "importScope": "COMPONENT", "importMode": "STAGE"}]'
```

A SAFETY_CONTEXT document is uploaded the same way:

```bash
rearm addartifact -i "$REARM_API_ID" -k "$REARM_API_KEY" -u "$REARM_URL" \
    --component c6c3223f-7ad0-4d99-a69e-5afa151c71ca --version 1.0.5 \
    --artifacts '[{"filePath": "./safety-context.cdx.json", "type": "SAFETY_CONTEXT", "displayIdentifier": "iec62304-classes", "importScope": "COMPONENT"}]'
```

**Who can make an import take effect.** Any key that may add artifacts to the release can upload the document. A statement or level takes effect automatically only when the uploading key itself holds Finding Analysis write at the import scope: on the release for `RELEASE`, on the component for `COMPONENT`, at the organization for `BRANCH` and `ORG`; `RESOURCE_GROUP` never takes effect automatically. Otherwise it is staged for review (reason `NO_FINDING_ANALYSIS_WRITE` in the summary); other reasons can stage it too, and the summary names them. Component keys and organization-wide read-write keys never hold Finding Analysis write: use a FREEFORM key granted it at the scope you import to. A personal (USER) key holds only what both the key and its owner hold now. A `userIssuerClassOverride` that raises trust (`THIRD_PARTY`, then `VENDOR`, then `SELF`) also needs that permission; without it the override is ignored and the summary says so. After `rearm login`, the key the session is bound to is judged.

**The import summary.** stdout keeps the JSON answer; for each VEX or SAFETY_CONTEXT artifact the CLI prints the server's import summary on stderr, then a final check line, for example:

```
import VEX --artifacts[0] "vendor-vex" artifact 0f1e2d3c-4b5a-6978-8a9b-0c1d2e3f4a5b: IMPORTED
  total=12 auto-accepted=0 staged=9 unchanged=- unmatched=3 errored=0 auto-rejected=0 attestations-deferred=0 awaiting-sbom=-
  staged-by-reason: NO_FINDING_ANALYSIS_WRITE=9
  note: the uploading key does not hold Finding Analysis write at the import scope; these statements wait for review
import check passed: 1 of 1 VEX/SAFETY_CONTEXT artifacts imported
```

An artifact counts as imported when the server stored at least one of its statements (auto-accepted, staged, auto-rejected or unchanged). Statements that matched no component of the release's SBOM, errored statements and an unreadable document import nothing.

**Exit codes:**

| Exit | Meaning |
|---|---|
| 0 | every VEX or SAFETY_CONTEXT artifact imported something (or the upload completed and `--allow-import-failure` was given) |
| 1 | the call did not complete or nothing was sent: an input error, the server refused the call, the server refused the CLI's question about which import result fields it reports, a transport error, or `--wait-for-sbom` ran out |
| 3 | the upload completed, but an artifact imported nothing or its result is unknown; the artifacts are stored, so a re-run uploads them again |

**Flags for the import:**

- **--allow-import-failure** - exit 0 even when a VEX or SAFETY_CONTEXT artifact imported nothing or its result is unknown (the summary is still printed); also uploads such an artifact on a source code entry or nested under another artifact, unchecked. It is read only from the command line: `REARM_ALLOW_IMPORT_FAILURE` and the config file do not set it, so put it on the step's own command. It does not cover a server that refuses the CLI's question about which import result fields it reports: the CLI then uploads nothing and exits 1 with "Error: could not read which import result fields this server reports: ...; nothing was uploaded", with or without this flag, and re-running the step is safe.
- **--wait-for-sbom** - retry the upload while the release has no indexed SBOM, for at most this long (e.g. `10m`); `0` (the default) does not wait.

**What is refused before any request:**

- an artifact field this CLI does not know (upgrade the CLI for a field the server added later);
- `--artifacts` together with `--releasearts`, `--deliverablearts` or `--scearts` (put release artifacts in `--releasearts`);
- a VEX or SAFETY_CONTEXT artifact on a source code entry (`--scearts`) or nested under another artifact, unless `--allow-import-failure` is given, because its result cannot be checked; use `--releasearts` (the import runs against the release either way);
- a `digestRecords` scope `AS_UPLOADED`, `RAW_OCI_STORAGE` or `REARM`: ReARM computes those.

`addrelease`, `addreleases`, `addodeliverable` and `getversion` store a VEX or SAFETY_CONTEXT artifact but never import it, so they refuse one unless `--allow-import-failure` is given (then each such artifact gets a notice and the call runs as before). Upload it with `addartifact` once the release's SBOM is indexed.

**Flags:**

- **addartifact** - command that denotes we are adding artifacts to an existing release, deliverable, or SCE
- **-i** - flag for component api id or organization-wide read-write api id (required)
- **-k** - flag for component api key or organization-wide read-write api key (required)
- **--component** - flag to denote component uuid (optional). Required if organization-wide read-write key is used, ignored if component specific api key is used
- **--version** - release version to add artifacts to (either version+component or release uuid must be provided)
- **--release** - release UUID to add artifacts to (alternative to version+component)
- **--artifacts** - artifacts JSON array for simple mode (optional). Defaults to release artifacts. Cannot be combined with `--releasearts`, `--deliverablearts` or `--scearts` (refused before any request)
- **--releasearts** - release artifacts JSON array (optional). Artifacts attached directly to the release
- **--deliverablearts** - deliverable artifacts JSON array (optional). Each entry must specify deliverable UUID and artifacts. Format:
```json
[{
  "deliverable": "uuid-of-deliverable",
  "artifacts": [{ artifact object }]
}]
```
- **--scearts** - source code entry artifacts JSON array (optional). Each entry must specify SCE UUID and artifacts. Format:
```json
[{
  "sce": "uuid-of-sce",
  "artifacts": [{ artifact object }]
}]
```

**Artifact Object Format:**

All artifact objects follow the same format as in `addrelease`:

```json
{
  "filePath": "./path/to/file",
  "type": "BOM",
  "bomFormat": "CYCLONEDX",
  "storedIn": "REARM",
  "inventoryTypes": ["SOFTWARE"],
  "displayIdentifier": "unique-identifier",
  "tags": [{"key": "category", "value": "security"}]
}
```

`status` and `digestRecords` (`[{"algo": "SHA_256", "digest": "<hex>", "scope": "ORIGINAL_FILE"}]`, scope `ORIGINAL_FILE` or `OCI_STORAGE`) are also accepted.

**Import fields (VEX and SAFETY_CONTEXT):**

When `type` is `VEX` or `SAFETY_CONTEXT`, three optional fields control the import. All may be omitted to accept the defaults:

| Field | Values | Default | Meaning |
|---|---|---|---|
| `importScope` | `ORG`, `RESOURCE_GROUP`, `COMPONENT`, `BRANCH`, `RELEASE` | `COMPONENT` | How broadly the imported statements apply |
| `importMode` | `AUTO_ACCEPT`, `STAGE`, `REJECT` | `AUTO_ACCEPT` | Whether matched statements are applied directly, staged for review, or rejected |
| `userIssuerClassOverride` | `SELF`, `VENDOR`, `THIRD_PARTY` | derived from upload context | Overrides the derived issuer class; raising trust needs Finding Analysis write at the import scope |

`vexScope` and `vexImportMode` are deprecated aliases of `importScope` and `importMode`; they are still sent, with a notice, and the generic field wins when both are set.

**Common Use Cases:**

1. **Add SBOM after release creation**: When SBOM generation happens in a separate pipeline step
2. **Add attestations**: Add build attestations or signatures after the build completes
3. **Add security reports**: Attach vulnerability scans or compliance reports to deliverables
4. **Add documentation**: Attach release notes or user documentation to releases
5. **Update existing artifacts**: Add new versions of SBOMs with updated vulnerability data

**Important Notes:**

- At least one of `--artifacts`, `--releasearts`, `--deliverablearts`, or `--scearts` must be provided
- Deliverable and SCE UUIDs can be obtained from the release details in ReARM UI or API response
- All artifacts are processed through rebom service for deduplication
- REARM digests are generated for all BOM artifacts
- Merged SBOM is automatically reconciled after artifacts are added

---

## 15. Use Case: DevOps Commands
Base Command: `devops`
See [devops documentation](docs/devops.md)

---

## 16. Use Case: Probe SBOM

N.B. This use-case is currently in preview (demo-only) mode, not enabled by default in any ReARM distribution.

This use case submits an SBOM file to ReARM for security probing via Dependency-Track. The command is asynchronous: it submits the SBOM, then polls every 10 seconds until probing is complete, displaying a spinner in the meantime.

On completion, integer security metrics are printed as JSON. Use `--debug true` to print the full metrics payload including strings, booleans, and vulnerability/violation/weakness details.

Sample command:

```
rearm-cli probesbom -i $APIKEY_ID -k $APIKEY_SECRET -u $REARM_URI \
  --infile sbom.json
```

With optional component and branch scope:

```
rearm-cli probesbom -i $APIKEY_ID -k $APIKEY_SECRET -u $REARM_URI \
  --infile sbom.json \
  --componentuuid $COMPONENT_UUID \
  --branchuuid $BRANCH_UUID
```

**Flags:**

- **-i** - API Key ID (required).
- **-k** - API Key Secret (required).
- **-u** - ReARM server URI (required).
- **--infile** - Path to the SBOM file to probe (required). Supports CycloneDX and SPDX formats.
- **--componentuuid** - Component UUID to scope the probing run (optional).
- **--branchuuid** - Branch UUID to scope the probing run (optional).
- **-d** / **--debug** - Set to `true` to print the full metrics JSON including all string, boolean, and nested vulnerability/violation/weakness details (optional, default `false`).

**Normal output** (integer fields only):

```json
{
  "critical": 2,
  "high": 5,
  "medium": 12,
  "low": 3,
  "unassigned": 0,
  "vulnerabilities": 22,
  "vulnerableComponents": 8,
  "components": 134,
  "suppressed": 1,
  "findingsTotal": 22,
  "findingsAudited": 0,
  "findingsUnaudited": 22,
  "inheritedRiskScore": 47,
  "policyViolationsTotal": 0
}
```

Fields with `null` values are omitted from the normal output.

**Debug output** includes the complete `DependencyTrackMetrics` object with all fields, including `dependencyTrackFullUri`, submission status, scan timestamps, and full vulnerability/violation/weakness details with aliases and severity sources.

---

## 17. Use Case: Download Artifact

N.B. This use-case is currently in preview (demo-only) mode, not enabled by default in any ReARM distribution.

Download an artifact from ReARM to a local directory. By default downloads the processed BOM artifact; use `--raw` to download the raw (unprocessed) artifact instead.

The output filename is taken from the `Content-Disposition` header returned by the server. Use `--outfile` to override it with a custom filename.

Sample command:

```
rearm-cli downloadartifact -i $APIKEY_ID -k $APIKEY_SECRET -u $REARM_URI \
  --artifactuuid $ARTIFACT_UUID \
  --outdirectory ./downloads
```

Download raw artifact with a custom filename:

```
rearm-cli downloadartifact -i $APIKEY_ID -k $APIKEY_SECRET -u $REARM_URI \
  --artifactuuid $ARTIFACT_UUID \
  --outdirectory ./downloads \
  --raw --outfile my-sbom.json
```

Download a specific artifact version:

```
rearm-cli downloadartifact -i $APIKEY_ID -k $APIKEY_SECRET -u $REARM_URI \
  --artifactuuid $ARTIFACT_UUID \
  --outdirectory ./downloads \
  --version 2
```

**Flags:**

- **-i** - API Key ID (required).
- **-k** - API Key Secret (required).
- **-u** - ReARM server URI (required).
- **--artifactuuid** - UUID of the artifact to download (required).
- **--outdirectory** - Path to the directory where the file will be written (required). Created automatically if it does not exist.
- **--outfile** - Override the output filename (optional). Default is the filename from the server's `Content-Disposition` header.
- **--raw** - Download the raw (unprocessed) artifact instead of the processed BOM (optional, default `false`).
- **--version** - Specific artifact version to download (optional, default is latest).
- **-d** / **--debug** - Set to `true` to print the resolved URL, `Content-Disposition` header, and filename (optional).

**Output:** Prints the full path of the written file on success.

---

## 18. Use Case: Register PullRequest with ReARM
Base Command: `pullrequest`

Subcommand group for managing first-class PullRequest entities. Currently exposes a single `upsert` subcommand.

### `rearm pullrequest upsert`

Registers (or refreshes) a first-class PullRequest entity in ReARM, keyed by `(targetVcsRepository, identity)`. Designed to be called **unconditionally on every `pull_request` CI event** so the PR row exists regardless of whether a release is also being created on the same commit.

This sidesteps the push/pull_request race that breaks the inline `--pr-*` flags on `addrelease` / `getversion`: GitHub fires both events for the same head commit, and whichever event creates the release first sees `DO_BUILD=true` and registers the PR; the other sees `DO_BUILD=false` and never runs the inline upsert. With `pullrequest upsert` you call the registration explicitly, before the `DO_BUILD` check, so the PR is always recorded.

The upsert is **idempotent on `(targetVcs, identity)`** — safe to call multiple times per CI run (e.g. once per component in a monorepo).

**Sample command (FREEFORM key, vcsUri path):**

```bash
docker run --rm registry.relizahub.com/library/rearm-cli \
    pullrequest upsert \
    -i freeform_api_id \
    -k freeform_api_key \
    -u https://demo.rearmhq.com \
    --identity 42 \
    --state OPEN \
    --vcsuri https://github.com/example/repo \
    --repo-path backend \
    --commit a1b2c3d4e5f6 \
    --title "Add user authentication" \
    --source-branch-name feature/auth \
    --target-branch-name main \
    --endpoint https://github.com/example/repo/pull/42
```

**Sample command (COMPONENT key — component is implicit):**

```bash
rearm pullrequest upsert \
    -i component_api_id \
    -k component_api_key \
    -u https://demo.rearmhq.com \
    --identity 42 \
    --state OPEN \
    --commit a1b2c3d4e5f6
```

**Allowed API key types:** `COMPONENT`, `FREEFORM` (with appropriate scope — org-wide WRITE or COMPONENT scope on the target), or `ORGANIZATION_RW`. Other ORGANIZATION_* (read-only) types are rejected.

| Key type | How target VCS is resolved |
|---|---|
| `COMPONENT` | Implicit — the key identifies its component. `--component` / `--vcsuri` are not needed (and `--component` must match the bound component if supplied). |
| `ORGANIZATION_RW` / `FREEFORM` | Supply either `--component <uuid or name>` or `--vcsuri` (+ `--repo-path`). When both are present, `--component` wins. |

**Flags:**

- **-i** - API Key ID (required).
- **-k** - API Key Secret (required).
- **-u** - ReARM server URI (required).
- **--identity** - SCM-side identity of the PR / MR / change-list (required, string). GitHub PR numbers (`"42"`), GitLab MR iids, Gerrit change-ids — all flow through the same flag. Identity is opaque to ReARM; uniqueness is enforced jointly with the target VCS repository.
- **--state** - PR state (required). Supported values: `OPEN`, `CLOSED`, `MERGED`.
- **--component** - Component UUID or name (optional). Required for ORG_RW/FREEFORM keys when not using `--vcsuri`. Not needed for COMPONENT keys (component is implicit). An unknown name is an error; the pull request is not registered by repository instead. With a name, `--vcsuri` must be that component's repository; with a UUID it is ignored.
- **--vcsuri** - VCS repository URI (optional). For ORG_RW/FREEFORM keys when `--component` is not supplied. The repo is auto-created in ReARM if it doesn't already exist. Not used by COMPONENT keys.
- **--repo-path** - Repository path for monorepo components (optional, used with `--vcsuri`).
- **--vcs-display-name** - Display name for the VCS repository (optional, used with `--vcsuri` when auto-creating).
- **--commit** - Commit SHA (optional). When the SCE for `(targetVcs, commit)` already exists, the PR head is advanced to that SCE in the same call. When the SCE doesn't exist yet, the PR row is registered without a head; the subsequent `addrelease` call (which carries the same `--pr-*` flags) advances the head once the SCE is persisted.
- **--title** - PR title (optional).
- **--source-branch-name** - Source branch name (optional, the branch the PR is being merged from).
- **--target-branch-name** - Target branch name (optional, the branch the PR is being merged into, e.g. `main`).
- **--endpoint** - URL of the PR in the upstream SCM (optional).

**CI guidance:** call `pullrequest upsert` from your CI workflow on every `pull_request` event, before any release-creation step. The standard rearm-actions `initialize` step does this automatically (see the [PR registration step](https://github.com/relizaio/rearm-actions/blob/main/initialize/action.yaml)) — no extra wiring needed if you use the action.

---

## 19. [AI Agent Commands](docs/agentic.md)
    19.1. [Session lifecycle (init / touch / close)](docs/agentic.md#1-session-lifecycle-commands)
    19.2. [Commit trailer format](docs/agentic.md#2-commit-trailer-format)
    19.3. [Shipping commit metadata with trailers](docs/agentic.md#3-shipping-commit-metadata-to-rearm-with-trailers)
--- 

## 20. Use Case: Send Batched Release Metadata to ReARM

Base Command: `addreleases`

Creates several releases on ReARM in a single **all-or-nothing** call. If any release in the batch fails (validation, authorization, duplicate version, etc.), none are persisted. Actions that rules fire when a release is saved (integration triggers, external validations, emails, pull request comments, VDR snapshots) and the pull request check run are sent as each release is saved and are not recalled when a later release of the batch is refused. This is the batch counterpart to `addrelease` (Use Case 2). The all-or-nothing promise covers the release records (releases and the components and branches the batch creates): files already uploaded for the batch and the source code entries and VCS repository registered for it are kept when a batch fails, and a repeated batch reuses them.

The key difference from calling `addrelease` once per component is **auto-integration behavior**. When several component releases in one batch are dependencies of the same product Feature Set (with auto-integrate enabled), the backend fires product auto-integration only **once per affected Feature Set for the whole batch** (deduplicated) — producing a single Product release that references every component release — instead of one Product release per component release. Use this when a CI run builds several component releases at once and you want a single product auto-integrate rather than one per component version.

Each release is supplied as an element of a JSON array read from a file via `--infile`. Every element has **exactly the same shape** as the input accepted by `addrelease` (the per-release `version`, `branch`/`component` (or `vcsuri`/`repo-path`), `lifecycle`, `sourceCodeEntry`, `commits`, `outboundDeliverables`, `artifacts`, `pullRequest`, etc.).

**Artifacts reference local files by path.** As with `addrelease`, you do not embed file bytes in the JSON — each artifact object carries a `filePath` field pointing at a local file, and the CLI reads each file and uploads it alongside the batch. Artifacts may appear at any of the same locations `addrelease` supports: release-level (`artifacts`), source-code-entry (`sourceCodeEntry.artifacts` or `commits[].artifacts`), and per-deliverable (`outboundDeliverables[].artifacts`).

Sample command:

```bash
docker run --rm -v "$PWD:/work" -w /work registry.relizahub.com/library/rearm-cli    \
    addreleases    \
    -i component_or_organization_wide_rw_api_id    \
    -k component_or_organization_wide_rw_api_key    \
    --infile ./batch.json
```

Sample `batch.json` (two releases, each carrying a CycloneDX SBOM):

```json
[
  {
    "component": "5a813e39-c453-444e-85cd-b618b7de6108",
    "branch": "main",
    "version": "1.4.0",
    "lifecycle": "ASSEMBLED",
    "sourceCodeEntry": {
      "commit": "9f1c2ab",
      "commitMessage": "fix: handle null tokens",
      "uri": "github.com/acme/widget",
      "type": "git",
      "artifacts": [
        { "displayIdentifier": "source-sbom", "type": "BOM", "bomFormat": "CYCLONEDX", "storedIn": "REARM", "filePath": "./sboms/widget-source.cdx.json" }
      ]
    },
    "outboundDeliverables": [
      {
        "displayIdentifier": "registry.acme.com/widget:1.4.0",
        "type": "CONTAINER",
        "softwareMetadata": { "packageType": "CONTAINER", "digests": ["sha256:abc123"] },
        "artifacts": [
          { "displayIdentifier": "deliverable-sbom", "type": "BOM", "bomFormat": "CYCLONEDX", "storedIn": "REARM", "inventoryTypes": ["SOFTWARE"], "filePath": "./sboms/widget-image.cdx.json" }
        ]
      }
    ],
    "artifacts": [
      { "displayIdentifier": "trivy-scan", "type": "SARIF", "storedIn": "REARM", "filePath": "./scans/widget.sarif" }
    ]
  },
  {
    "component": "7c0a1b2e-1111-2222-3333-444455556666",
    "branch": "main",
    "version": "2.1.0",
    "lifecycle": "ASSEMBLED",
    "artifacts": [
      { "displayIdentifier": "gateway-sbom", "type": "BOM", "bomFormat": "CYCLONEDX", "storedIn": "REARM", "filePath": "./sboms/gateway.cdx.json" }
    ]
  }
]
```
For full specification refer to

`addReleasesProgrammatic(releases: [ReleaseInputProg!]!): [Release]` endpoint in ReARM's GraphQL [schema](https://raw.githubusercontent.com/relizaio/rearm/refs/heads/main/backend/src/main/resources/schema/schema.graphqls).

Flags stand for:

- **addreleases** - command that denotes we are sending metadata for several Releases to ReARM in one batch.
- **-i** - flag for component api id or organization-wide read-write api id (required). The same key is used for every release in the batch, so it must be authorized for each release's component.
- **-k** - flag for component api key or organization-wide read-write api key (required).
- **--infile** - path to a JSON file containing an array of release objects (required). Each object has the same shape as the `addrelease` input; artifacts reference local files via their `filePath` field.
- **--stripbom** - flag to toggle stripping of bom metadata for hash comparison (optional). Default is true. Supported values: true|false. Applied to every artifact in the batch.

Notes:

- Because the whole batch is uploaded in one request, the server's max upload size applies to the **sum** of all artifact files in the batch, not per release.
- `lifecycle` is taken from each release object (e.g. `"ASSEMBLED"`); only `ASSEMBLED` releases trigger product auto-integration, matching `addrelease` behavior.
- Authorization is enforced **per release** against the supplied key — a key authorized for some but not all of the batch's components will cause the entire batch to be rejected.

---

# Development of ReARM CLI

## Adding dependencies to ReARM CLI

Dependencies are handled using go modules and imports file is automatically generated. If importing a github repository use this command first:

```bash
go get github.com/xxxxxx/xxxxxx
```

You then should be able to add what you need as an import to your files. Once they've been imported call this command to generate the imports file:

```bash
go generate ./internal/imports
```
