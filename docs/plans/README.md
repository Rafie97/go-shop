# Go Shop plans

Go Shop is its own product, and these plans build new features. `CLAUDE.md`
holds the decisions and rules every plan follows. Start with "What Go Shop is".

## Current work

Run one phase per Cline task, in this order, and commit each one separately:

| Step | Phase | What it adds | Status |
|---|---|---|---|
| 1 | [Plan 10](10-owner-and-permissions.md), phase 1 | Owner, roles and permissions | Not started |
| 2 | Plan 10, phase 2 | Authenticator codes | Not started |
| 3 | [Plan 09](09-bitcoin-payments.md), phase 1 | Invoices and payments | Not started |
| 4 | Plan 09, phase 2 | Bitcoin screens | Not started |
| 5 | Plan 09, phase 3 | Refunds in cash or by the owner | Not started |
| 6 | Plan 09, phase 4 | Refund wallet | Not started |
| 7 | Plan 09, phase 5, with plan 10, phase 3 | Installer, backups and updates | Not started |
| 8 | `CLAUDE.md` check, below | One accurate guide | Not started |

Use Act mode with reasoning set to high, and start a **new Cline task for each
step** so the context stays small. Use this prompt, with the plan and phase
filled in:

> Read `CLAUDE.md`, then read all of `docs/plans/NN-name.md`. Implement only
> phase N. Work through its steps in order. Add the tests from its Verify
> section that apply to this phase, run every command there, and fix any
> failures. Update `CLAUDE.md` as the plan describes, and set this step to
> "Done" in `docs/plans/README.md`, in the same commit. If a step is unclear,
> or breaks a decision in "What Go Shop is", stop and ask.

Have each step reviewed before starting the next.

**The `CLAUDE.md` check (step 8).** Read the whole file against the code. Fix or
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
