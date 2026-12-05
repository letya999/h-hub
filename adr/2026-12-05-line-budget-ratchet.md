# Line budgets ratchet downward

Status: accepted (owner decision, 2026-12-05).

The form ceilings and one service ceiling constrained the shape of code but left contracts, tests, tools and new files without a ceiling, so connector growth moved sideways. `moduleBudgets` covered one module and `maxServiceLines` one service; neither primitive could cover the repository without a second parallel table.

Every Go directory has one production and one test line budget in `archtest`. Every Go file is accounted to exactly one entry. Exceeding a budget fails; a budget at least three percent above fact also fails and must be lowered with the deletion. Raising a budget is an owner decision in its own commit. Documentation lines use the same rule. Unreferenced locale keys and unreachable functions are defects, not exceptions.

This decision replaces `maxServiceLines` and `moduleBudgets` with the single budget table. A change plan names removals and merged paths before additions, a ceiling is met by deleting code rather than splitting it, and each stage reports the budget delta it leaves behind.
