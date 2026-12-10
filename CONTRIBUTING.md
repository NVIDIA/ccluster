# Contributing

Thanks for your interest in contributing! This project is licensed under the
[Apache License 2.0](LICENSE), and we welcome contributions via pull requests.

## Pull requests

You may use AI tools to write a contribution. A person still owns every pull request:
that person reviews it, tests it and answers for it in review. These rules apply to
every author, maintainers included.

### Review and run the change yourself

- Read every changed line before you open the pull request, and be ready to explain
  each one in review.
- Run the change the way a user would reach it, not only its unit tests: deploy the
  operator or chart and exercise the path it changes, or run the commands a
  documentation change describes. [Testing](docs/testing.md) lists the test layers.
- Do not let an agent open pull requests or answer review comments without your
  review. We do not accept a pull request that no person has checked.

### Show what you tested

- After you open the pull request, add a comment about what CI does not show. List
  what you ran beyond CI, such as a deployment to a cluster or the commands a
  documentation change describes, with the commands and their results or the relevant
  output. Say what you could not run and why. When CI covers the whole change, one line
  that says so is enough. Keep this out of the description, which becomes the commit
  message on `main`.
- CI runs on kind clusters with no GPU and no cloud provider. If the change shows its
  effect only on real hardware or a real cluster, such as GPU Operator or MIG settings,
  network or storage drivers, or cloud load balancers, the comment includes evidence
  from one: the cluster and hardware, the commands, and the output that shows the change
  working.
- Without that evidence, open the pull request as a draft and say what you could not
  verify. Link an issue whose acceptance criteria need that hardware with `Refs #123`,
  not a closing keyword such as `Closes #123` or `Fixes #123`, which closes the issue
  on merge.
- A maintainer may add the `needs-hardware-validation` label to such a pull request. A
  CI check fails while the label is on, and a maintainer removes it after seeing the
  evidence.

### Disclose AI assistance

- If an AI tool generated code, tests, documentation or the pull request text, end the
  description with one plain-text line that names the tool and what it did, for example
  `AI assistance: <tool and model> drafted the Verifier and its tests.`
- Add a `Co-authored-by: <tool and model> <address>` trailer to each commit the tool
  helped write. GitHub keeps these trailers in the squash-merge commit.

### Make each pull request worth a review

- Every pull request is for an issue. Link it in the description with `Closes #123`
  when the pull request resolves it, or `Refs #123` otherwise. If no issue exists, open
  one first, so the problem is agreed on before the code is reviewed. A CI check fails
  until the description links an existing issue. Dependabot and release pull requests
  need none.
- Do not open pull requests that each fix one typo, reword one comment, reformat code
  or rename something. Group such changes into one pull request, or report them in an
  issue.

## Signing Your Work

We require that all contributors "sign off" on their commits. This certifies
that you wrote the contribution or otherwise have the right to submit it under
an open source license. We use the [Developer Certificate of Origin (DCO)](https://developercertificate.org/)
to manage this process.

Any contribution which contains commits that are not signed off will not be
accepted.

To sign off on a commit, use the `--signoff` (or `-s`) flag when committing:

```
git commit -s -m "Add cool feature."
```

This appends the following to your commit message:

```
Signed-off-by: Your Name <your@email.com>
```

Use your real name (no pseudonyms or anonymous contributions) and an email
address that matches the one you commit with. By signing off, you agree to the
DCO below.

### Developer Certificate of Origin

```
Developer Certificate of Origin
Version 1.1

Copyright (C) 2004, 2006 The Linux Foundation and its contributors.

Everyone is permitted to copy and distribute verbatim copies of this
license document, but changing it is not allowed.


Developer's Certificate of Origin 1.1

By making a contribution to this project, I certify that:

(a) The contribution was created in whole or in part by me and I
    have the right to submit it under the open source license
    indicated in the file; or

(b) The contribution is based upon previous work that, to the best
    of my knowledge, is covered under an appropriate open source
    license and I have the right under that license to submit that
    work with modifications, whether created in whole or in part
    by me, under the same open source license (unless I am
    permitted to submit under a different license), as indicated
    in the file; or

(c) The contribution was provided directly to me by some other
    person who certified (a), (b) or (c) and I have not modified
    it.

(d) I understand and agree that this project and the contribution
    are public and that a record of the contribution (including all
    personal information I submit with it, including my sign-off) is
    maintained indefinitely and may be redistributed consistent with
    this project or the open source license(s) involved.
```
