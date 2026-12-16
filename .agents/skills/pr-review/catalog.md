# Catalog chart checks

Part of the pr-review skill. Run every check below for each chart under `catalogs/` that
the PR changes.

CI lints and renders every catalog chart, and test-e2e installs only the cluster_base
charts that `installClusterBase` in `test/e2e/clusters_test.go` names. Every other chart
merges without an install, so these checks stand in for one.

## Rendered diff

Render the chart at the merge base and at the PR head with the same values, and review
the diff object by object. Use the head's `ci/*-values.yaml` or the chart's defaults,
plus values that reach each template branch the PR changes. For an upstream chart bump,
this diff is the change. A chart with dependencies needs `helm dependency build` on each
copy first, with its repositories added as `hack/helm-lint-catalogs.sh` adds them.

```bash
head=<head>   # a PR: git fetch origin pull/<number>/head:pr-<number>, then head=pr-<number>
base=$(git merge-base origin/main "$head")
chart=catalogs/<path>
tmp=$(mktemp -d)
for rev in "$base" "$head"; do
  mkdir -p "$tmp/$rev"
  git archive "$rev" "$chart" | tar -x -C "$tmp/$rev"
done
values="$tmp/$head/$chart/ci/<case>-values.yaml"   # drop -f below to use the defaults
for rev in "$base" "$head"; do
  helm template ci "$tmp/$rev/$chart" -n ccluster-ci -f "$values" > "$tmp/$rev.yaml"
done
diff -u "$tmp/$base.yaml" "$tmp/$head.yaml"
```

The report lists each changed object with one line on what changed, so the reader
reviews the rendered result rather than the template source.

## Upgrade

Argo CD applies the new render over the objects the old one created. A change to an
immutable field, such as a Deployment's selector or a StatefulSet's
volumeClaimTemplates, fails the sync. Applications sync with prune
(`internal/controller/cp/cclcomponentset_builder.go`), so a renamed object is deleted
and created again. CRDs need their own look: Argo CD v3.5.1 puts no tracking id on a
CRD, so deleting a component's Application leaves its CRDs and their CRs in place.

While ccluster has no production installs, an upgrade break is a suggestion, and the
changelog fragment must state it accurately.

## Older catalog revisions

A catalog can be pinned to a revision older than the operator, so a Verifier keeps
working on what older revisions render, and drift rules are only added: a chart that
renames an object keeps the rule for the old name. Health functions follow the same rule
for their own reason; see [component health](../../../DESIGN.md#component-health).
Breaking any of these is a hard finding, whatever the upgrade rule above says.

## Install evidence

The PR or its comments say where the change was installed, both fresh and as an upgrade
from the previous revision. When neither says, the report asks the author. For an
external or AI-generated PR whose change only a real cluster can prove, missing evidence
is a hard finding.
