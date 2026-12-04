# commentlint

`commentlint` keeps comments in `internal/**/*.go` useful and keeps the volume
of prose from growing. It is a plain `go run` tool with no dependencies.

## What it rejects

Every non-test Go file under `internal/` is parsed with `go/parser`, and each
comment line is checked against these rules:

| Rule | Rejected | Allowed |
|---|---|---|
| `local-path` | `C:\Users\...`, `/Users/...` | placeholders such as `C:\Users\<user>` are still rejected in comments |
| `email` | any email address | — |
| `narrative` | `以前は`, `旧実装`, `以前の実装`, `previously`, `used to be`, `moved from`, `was previously`, `in the old` | present-tense descriptions of what the code does and why |
| `audit-id` | `F-45`, `I-12`, `DRAW-3`, `HUD-7`, `MAP-2`, `SESS-9`, `THM-1`, `A11Y-4` | ticket links, if a link is genuinely needed |
| `todo` | `TODO`, `FIXME`, `XXX` with no owner and no URL | `TODO(owner): ...` or a `TODO: ... https://...` line in the same comment |

The audit-ID and narrative rules target the usual review comments: they
describe history ("this used to ...") or point at a tracking system that only
the author can see. A comment should say what the code does now and why it is
written this way.

`_test.go` files are excluded, so test scaffolding can stay chatty.

## The baseline is a ratchet

`tools/commentlint/baseline.json` records two things per file:

```json
{
  "commentLines": {
    "internal/nativeui/app.go": 1234
  },
  "violations": {
    "internal/nativeui/app.go": {"audit-id": 7, "narrative": 2}
  }
}
```

* `commentLines` is the number of source lines occupied by comments (a line
  that only carries a trailing comment counts once). It is a ceiling: the
  measured value may be lower, never higher.
* `violations` grandfathers the comment debt that existed when the rule was
  introduced. A file may keep at most that many banned comments per rule; the
  count may shrink, never grow. New files start at zero.

Because the numbers only go down, every cleanup makes the next regression
impossible. Regenerating with `-update` after removing comments lowers the
ceiling; raising it is possible, but then the baseline diff is visible in the
pull request and has to be reviewed on purpose.

## Usage

```sh
go run ./tools/commentlint          # check the tree against the baseline
go run ./tools/commentlint -v       # print every finding as file:line: reason
go run ./tools/commentlint -update  # rewrite the baseline from the current tree
go run ./tools/commentlint -base /tmp/base-baseline.json
```

`-update` is idempotent and sorts its output, so re-running it on an unchanged
tree produces no diff. It cannot be combined with file arguments or `-base`.

Any non-test Go file under `internal/` is a target. Pass repository-relative
or absolute file paths to check only those files (the pre-commit hook uses
this). A file that is absent from `baseline.json` fails with a pointer to
`-update`; this is how new files enter the ratchet.

## CI

`.github/workflows/ci.yml` runs `go run ./tools/commentlint` on every push and
pull request. On a pull request it additionally fetches the base branch's
baseline and runs `-base`: an existing file may not gain comment lines or
grandfathered violations, and a newly added file may not introduce any banned
pattern at all. A baseline update that increases a budget therefore fails the
PR check unless the diff is explained and the base baseline is intentionally
moved.

`.githooks/pre-commit` runs the linter on staged `internal/*.go` files so the
failure happens before the commit, not in CI. Enable it once per clone with:

```sh
git config core.hooksPath .githooks
```

## Why a ratchet, not a style guide

pstack's *encode lessons in structure* principle says a review lesson should
become a property of the repository, not a comment in a review thread: advice
in a document gets re-litigated on the next pull request, while a check that
fails in CI is applied by everyone without a reviewer remembering it. A fixed
line cap would either block the existing codebase or be ignored, so the debt
is frozen in a checked-in baseline instead and the baseline itself is the
lesson: comment volume and slop can only go down. The visible `baseline.json`
diff is the place where a deliberate exception gets argued, which is exactly
where that argument belongs.
