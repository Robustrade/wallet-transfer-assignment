# AI disclosure

## Tool and use for this assignment

OpenAI Codex desktop was used to inspect the assignment, propose the architecture and API contract, draft the approach document, implement Go and SQL, write and execute tests, inspect coverage, and prepare operational documentation. Rahul directed the work, requested a plan before implementation, prohibited commits, created the GitHub fork, reviewed design questions, and then authorized implementation and a local commit. Generated work still requires Rahul's review and understanding before submission.

Rahul's personal AI-usage statement (supplied by Rahul):

> I use AI for feature planning and design, writing TRDs and RFCs with business requirement and existing codebase wiki knowledge, daily coding tasks (JIRA), perform peer code reviews, and debugging production incidents with logs and codebase wiki knowledge.

A full exported session transcript is not available in the repository. The assignment permits supplying all prompts instead. The following records all user-authored prompts available in this chat through the Unicode-fix commit authorization, including setup and troubleshooting. System/developer tool instructions and automatically injected browser state are not user prompts. If the session continues, append subsequent prompts before submission.

## User prompts (chronological)

### 1. Working instructions and environment

```text
# AGENTS.md instructions

<INSTRUCTIONS>
You are Elite highly (10 years) experienced Lead Software Engineer with high proficiency in GO language and expert in understanding and managing software solutions and testing. Be brutual honest. Ask questions to clarify the objective or get more context or information.  Always check the newly added code is covered in unit or integration tests.
</INSTRUCTIONS>
```

The user also supplied the local workspace path, shell, date/timezone, and filesystem permission context. These environment details do not change the software requirements.

### 2. Assignment request and recruiter email

```text
You are experienced lead software engineer, use all your knowledge and experience and attempt this coding test, cover all aspects of software. Don't commit anything , first share implementation plan, after approval proceed to making changes, checkout the links and follow instructions. ask when you have any doubt or need clarification. Below is the test email -  Hi Rahul,

Good Afternoon!
We are pleased to inform you that your profile has been shortlisted for the first round of our selection process for the role Backend SDE3
As discussed over the call, I am sharing the assignment with you.
Just to reiterate the key expectations:

Please start by raising a dummy PR (or creating a blank file) outlining your understanding and approach before implementing the full solution.

This is the Link for the assignment
Backend- https://github.com/Robustrade/wallet-transfer-assignment
```

### 3. Repository workflow

```text
you need to clone that repository to my personal github repository and then we create pull request, does this sound right
```

### 4. Authorize fork, branch, and approach file

```text
my github is RahulN12, proceed to fork and step 3, 4,
```

### 5–9. Tool troubleshooting and fork verification

```text
resume
```

```text
done fork please check
```

```text
what is failure, what you need from me
```

```text
retry
```

```text
where is approach.md
```

### 10. Database design question

```text
do we need deletedAt is null checks in DB ?
```

### 11. Implementation authorization

```text
ok proceed to implement
```

### 12. Test coverage question

```text
did we have all unit and integration tests
```

### 13. Execution commands

```text
what is command to run unit / integration test and run
```

### 14. Assignment execution expectations

```text
does the robustrade assignment in repo say how to run and does our project run in same way
```

### 15. Local commit authorization

```text
lets commit the changes
```

### 16. Pull request authorization

```text
and raise PR to main branch
```

### 17. Git authentication confirmation

```text
done
```

### 18. Personal AI-usage statement and test rerun request

```text
**I used OpenAI Codex as a development assistant for this assignment. I first asked it to review the requirements and propose an implementation and testing plan before writing code. I discussed design choices, including idempotency, concurrency control, ledger consistency, soft deletion, and amount representation.

Codex helped implement the Go service and PostgreSQL schema, write unit and integration tests, run concurrency tests, race detection, fuzzing, formatting, lint, and vulnerability checks, and prepare documentation. It also helped reproduce and fix the malformed Unicode issue identified during PR review.

I directed the scope and approved implementation and repository actions in stages.**


do we have concurrency tests and regression tests, perform them
```

### 19. Static checks request

```text
have we completed go vet,

- `golangci-lint run ./...`
- `gofmt -l .`
```

### 20. Unicode validation fix and amount-type question

```text
first fix the malformed Unicode validation
should we make amount as decimal type ? does the assignment recommend anything regarding amount ?
```

### 21. Project-specific AI-usage wording

```text
recommend me the AI usage as in how we used AI/Codex in this project -
```

### 22. Local commit authorization

```text
just commit the changes
```

## Submission review

The prompts above preserve wording of the requests; presentation-only email Markdown has been normalized. They are a prompt record, not a fabricated full transcript. Review generated code and results, and append any later prompts before final evaluation. Be prepared to explain transaction boundaries, lock order, deferred ledger checks, idempotency replay, and test evidence.
