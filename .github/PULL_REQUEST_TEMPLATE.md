<!--
⚠️  PR TITLE must follow Conventional Commits — it becomes the squashed commit
    subject on `main` and is enforced by the "Lint PR title" check:

        <type>(<optional scope>): <summary>

    types: feat | fix | docs | style | refactor | perf | test | build | ci | chore | revert
    e.g.   feat(catalogs): add retry policy to job_deployment

BEFORE OPENING THIS PR (rules: "Pull requests" in CONTRIBUTING.md):
  • Every PR is for an issue: open one first if none exists
  • Group typo, wording, formatting or rename fixes into one PR
  • Read every changed line yourself and run the change end to end. Do not open
    a PR that an agent wrote and submitted without your review.
  • A change that shows its effect only on real hardware or a real cluster (GPU,
    MIG, cloud load balancers) needs evidence from one. If you cannot run it
    there, do not open a PR: comment on the issue with what you found.
  • Sign off every commit (DCO):  git commit -s   (enforced by "Check Signed-off-by")
  • If an AI tool helped write a commit, add a Co-authored-by trailer for it
  • Add or update tests where it makes sense
  • Update docs (README / docs/ / python/README.md) if behavior changed

AFTER OPENING THIS PR:
  • Add a comment about what CI does not show: what you ran beyond CI and its
    results, and what you could not run. If CI covers the whole change, say so
    in one line. For a change that needs real hardware or a real cluster, include
    the evidence from it.

HOW THIS BODY IS USED:
    Everything inside HTML comments (like this block) is stripped from the commit
    message. Whatever visible text you write below becomes the BODY of the
    squashed commit on `main` — so write it for someone reading `git log`:
    plain text, no Markdown, no test plan.
    Link the issue this PR is for on a line of its own: "Closes #123" if it
    resolves it, otherwise "Refs #123".
    If an AI tool wrote code, tests, docs or this text, end the body with one
    line such as "AI assistance: <tool and model> drafted the tests."
-->
