# Go Shop plans

Go Shop is its own product, and these plans build new features. `CLAUDE.md`
holds the decisions and rules every plan follows. Start with "What Go Shop is".

## Current work

The steps run in this order, with one commit for each:

| Step | Phase | What it adds | Status |
|---|---|---|---|
| 1 | [Plan 10](10-owner-and-permissions.md), phase 1 | Owner, roles and permissions | Done |
| 2 | [Plan 11](11-tests.md), phase 1 | Test foundations | Not started |
| 3 | Plan 11, phase 2 | Real browser and container tests | Not started |
| 4 | Plan 10, phase 2 | Authenticator codes | Not started |
| 5 | [Plan 09](09-bitcoin-payments.md), phase 1 | Invoices and payments | Not started |
| 6 | Plan 09, phase 2 | Bitcoin screens | Not started |
| 7 | Plan 09, phase 3 | Refunds in cash or by the owner | Not started |
| 8 | Plan 09, phase 4 | Refund wallet | Not started |
| 9 | Plan 09, phase 5, with plan 10, phase 3 | Installer, backups and updates | Not started |
| 10 | `CLAUDE.md` check, below | One accurate guide | Not started |

## Running every step in one go

Before you start:

- Keep the computer awake and plugged in, with Docker Desktop running.
- In Cline, use Act mode with high reasoning. Turn on auto-approve for reading,
  editing and all commands, and set its request limit high enough for a night.
- Start one new task with this prompt:

> Read `CLAUDE.md`, `docs/plans/README.md` and `docs/plans/11-tests.md`. Create
> the branch `overnight-build` from `claude/finish-phases`. Do every step in the
> README's table that is not Done, in order, without waiting for me.
>
> For each step: read its whole plan again, build only that phase, and write the
> tests its Verify section lists. Run `scripts/test.sh` and
> `scripts/test.sh race`, plus `browser`, `fuzz`, `images` and `install` once they
> exist. Run independent checks at the same time. Update `CLAUDE.md` as the plan
> says, set the step's status, add an entry to `docs/plans/PROGRESS.md`, and
> commit. Then start the next step.
>
> Follow "Rules for an unattended run" in the README throughout. Begin now, and
> do not stop until every step is Done, Partly done or Blocked.

### Rules for an unattended run

1. **Never wait for an answer.** If something is unclear, choose the safest option
   that can be undone, write it under "Questions" in `PROGRESS.md`, and go on. If
   only breaking a decision in "What Go Shop is" would finish a part, leave that
   part out and say so.
2. **Commit only when every check passes.** Never skip, delete or weaken a test,
   or raise a time limit in `scripts/test-budgets.txt`, to get there. After three different attempts at one problem, take out the broken
   part, mark the step "Partly done", and describe what is missing.
3. **Go on past a problem only where it is safe.** Mark a step "Blocked" if it
   needs something missing from an earlier one. Steps 5 to 9 need step 4, steps 6
   to 8 need step 5, and step 8 needs step 7.
4. **Keep it on this computer.** Do not push, merge, publish images, run
   `scripts/release.sh` for real or create accounts. Downloading what a plan
   names is fine.
5. **No real money or services.** Use only the fakes. Never connect a real wallet
   or DuckDNS name, and never put a real password or key in a file.
6. **Leave other things alone.** Do not touch the development database, the
   `go-shop-app-1` and `go-shop-db-1` containers, other branches or files outside
   the repo. Remove only containers and volumes that your tests created. Never
   run `docker system prune`, `git reset --hard` or a force push.
7. **Leave things for a person to do.** List real phones, real certificates and
   real payments under "To check by hand" and go on.

Each entry in `PROGRESS.md` has: the step and commit, what was built, the last
lines of each check, what is missing, questions with the choice made, and what
to check by hand.

Nothing from this branch goes to `main` until someone has reviewed every commit.

## Running one step

Use the same prompt, name one step, and drop "without waiting for me".

**The `CLAUDE.md` check (step 10).** Read the whole file against the code. Fix or
remove anything that is no longer true, remove the *planned* marks, and merge
repeated rules. Keep "What Go Shop is" at the top, and move long details to
`docs/` with a link, so the file stays short enough to read in every task.

## Writing a new plan

Give it the next number and add its phases to the table above. Include the goal,
how the feature works in plain words, the facts it relies on, phases small
enough for one task each, what each phase changes in `CLAUDE.md`, and what the
tests must prove. Rules that apply to every plan belong in `CLAUDE.md`, not here.

## Finished work

Plans 00 to 08 ported the original Expo app and are done. They are history: do
not follow their rules, some of which no longer apply. [STATUS.md](STATUS.md)
records what each one changed.

00 [Setup and migrations](00-setup-and-migrations.md) ·
01 [Scan result escaping](01-scan-result-escaping.md) ·
02 [Responsive CSS](02-responsive-css.md) ·
03 [Item detail page](03-item-detail-page.md) ·
04 [Reviews and price history](04-reviews-and-price-history.md) ·
05 [Wishlists](05-wishlists.md) ·
06 [Checkout and receipts](06-checkout-and-receipts.md) ·
07 [Recipes on the Promo page](07-recipes-on-promo.md) ·
08 [Map search](08-map-search.md)
