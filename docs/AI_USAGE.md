# AI Usage Disclosure

## Tool

I used Cursor's coding agent (GPT-5.6 Sol) for this assignment.

## How I used it

I asked the agent to read the assignment and evaluator rubric, propose a plan,
and then implement that approved plan. I reviewed the design direction and used
the agent to create the Go service, PostgreSQL schema, tests, documentation, and
pull request. The agent also ran formatting, static checks, tests, and reviewed
the final diff. I remain responsible for the design decisions and can explain
the transaction, locking, idempotency, ledger, and failure behavior.

## Prompts

The complete user prompts from the session are reproduced below. Tool output and
the agent's intermediate implementation steps are visible in the Cursor session.

### Prompt 1

> check this repo. The company gave an assignment for interview.
> https://github.com/Robustrade/wallet-transfer-assignment/blob/main/README.md
>
> You can check Assignment.md also.
>
> I think you need to fork the repo or somthing. Please go through carefully and
> complete the assignement.
>
> let me know what you gonna do (the plan)

### Prompt 2

> Wallet Transfer Assignment
>
> Implement the plan as specified, it is attached for your reference. Do NOT
> edit the plan file itself.
>
> To-do's from the plan have already been created. Do not create them again.
> Mark them as in_progress as you work, starting with the first one. Don't stop
> until you have completed all the to-dos.

The attached approved plan specified the Go/PostgreSQL stack, package layout,
transaction sequence, schema constraints, behavioral tests, documentation, and
fork/branch/PR delivery steps implemented in this repository.

### Follow-up prompts

> why did you choose kavya as name?

> can check the access with this profile https://github.com/vidyadharbusam

> dont push the code yet

> update the code to fit my branch and create a branch for me.

> So is authentication in scope or not?

> how can I verify this?

> I mean how can I very the endpoints or project that is completed

> can you verify the @ASSIGNMENT.md that every line is fulfilled or not? let me
> know what is missing?

> ok create a PR with vidyadhar account

> done

> can you check that copilot added comments?

> can you fix locally first and let me review

> How did you fix the ledger append-only?

> ok push this code
