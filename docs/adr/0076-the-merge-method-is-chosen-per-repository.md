# 76. The merge method is chosen per repository

Status: accepted. Amends [ADR 0028](0028-a-ship-with-an-open-pr-moors-and-relaunches-for-each-feedback-round.md) and [ADR 0065](0065-auto-merge.md) (which method a merge uses).

## Context

Every merge Admiral makes used the repository's GitHub default merge method. A repository that merges by default but is meant to squash, or the reverse, could not be merged from Admiral the way its owners want, and the engineer had to merge on GitHub.

## Decision

**The engineer chooses the merge method for each repository of a fleet, among the methods GitHub allows that repository.**

- **Where it is stored.** `merge_methods` on the fleet in `config.json`: `<owner>/<repo>` to `merge`, `squash` or `rebase`. Keys match without regard to case. It lives on the station that owns the fleet, and a paired station sets it through the relay (`PUT /api/stations/<id>/ships/<session>/merge-method`, merge-guarded, capability `merge-method`).
- **The default.** A repository with no entry uses its GitHub default, as before.
- **The rule.** The method is the saved one when GitHub allows it, else the GitHub default. One helper decides it for the Merge act, a stack merge, campaign auto-merge, per-ship auto-merge and the ship's `merge_method`, so the ship shows what the merge will use.
- **Offered only what is allowed.** GitHub's allowed list (`mergeCommitAllowed`, `squashMergeAllowed`, `rebaseMergeAllowed`) is read with the default, cached per fleet and repository, and read again before a save and after a failed merge.
- **A crossed ship** ([ADR 0056](0056-each-station-keeps-its-own-fleets-and-a-link-only-lets-ships-cross.md)) merges on the station that runs it, so that station's fleet setting applies, not the launching fleet's.
- **AdmiralBot cannot set it.** The route takes the merge token, like Merge.

## Considered options

- **Per repository, in the fleet** (chosen). The method belongs to how a repository's history is kept, and the fleet is where Admiral already keeps per-repository settings.
- **One method per fleet.** Simple, but a fleet's repositories differ.
- **Per ship.** Every ship of a repository would need the choice again.
- **Change the repository's setting on GitHub.** Admiral would write to a repository it only merges into.

## Consequences

- An older Admiral refuses a `config.json` that has `merge_methods` (unknown fleet key), so a downgrade means removing it first.
- A method the repository stops allowing is not an error: merges fall back to the GitHub default until the engineer chooses again.
- A station from before this decision has no `merge-method` capability, and the page can say it may need an update.
