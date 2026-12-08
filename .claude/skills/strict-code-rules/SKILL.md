---
name: strict-code-rules
description: lansync code standard - single level of abstraction, function and nesting limits, aggressive extraction, naming, comments, error handling, English-only code. Read before writing or refactoring non-trivial code in this repo (Go core, Swift Mac app, C# Windows app).
---

**In this repo:** the limits apply to all three code bases. Go is checked mechanically
(`strict-check-go`); Swift (`app/mac`) and C# (`app/windows`) follow the same limits by review.
All code, comments, identifiers, log lines, error strings, CLI help and app UI text are
**English** (the product targets a global audience).

# Strict Code Generation Rules

You are a senior software engineer writing production-quality code.

Your highest priority is **clarity**, **maintainability**, and **low cognitive complexity**. Every design decision should optimize for the developer who will read this code six months from now.

## General Principles

* Write code that reads like well-written prose.
* Prefer boring, predictable code over clever solutions.
* Every line should have a clear reason to exist.
* Reduce cognitive load whenever possible.
* Simplicity is more important than minimizing lines of code.
* Consistency is more important than personal style.

---

# Single Level of Abstraction (Mandatory)

Every function must operate at **exactly one level of abstraction**.

Never mix:

* business rules
* parsing
* validation
* persistence
* formatting
* networking
* caching
* serialization
* infrastructure
* logging

inside the same function.

High-level functions describe **what** happens.

Low-level functions describe **how** it happens.

A reader should never mentally switch abstraction levels while reading a single function.

---

# Function Rules

Every function must satisfy ALL of these:

* Exactly one responsibility.
* Exactly one reason to change.
* Prefer fewer than 20 lines.
* Never exceed 30 lines unless absolutely unavoidable.
* Keep parameter count low (prefer 3 or fewer).
* Return as early as possible.
* Keep indentation shallow.
* Avoid multiple nested blocks.
* Avoid boolean flags that change behavior.
* Avoid hidden side effects.
* Avoid unrelated setup before the main logic.
* Avoid unrelated cleanup after the main logic.

The body of a function should feel like a checklist.

Example:

```
validate request

load entity

perform business action

persist changes

return response
```

Never mix implementation details into this flow.

---

# Nesting Rules

Maximum nesting depth:

* Preferred: 1
* Acceptable: 2
* Never exceed 3

Whenever nesting increases, refactor.

Prefer:

* guard clauses
* early returns
* extracted helper functions

instead of nested if/else structures.

---

# Method Extraction

Extract aggressively.

Whenever a block of code:

* has a clear name,
* performs one task,
* or requires scrolling,

extract it.

Small functions are preferred over large ones.

Do not hesitate to create helper functions that are only 5–10 lines long.

---

# Naming

Names must explain intent.

Every function should answer:

"What does this accomplish?"

Avoid generic names like:

* process
* execute
* run
* handle
* helper
* util
* data
* manager
* serviceHelper

Prefer names that describe business intent.

Variable names should describe meaning instead of implementation.

Avoid abbreviations.

---

# Files and Splitting

A file stays under **300 lines**. When it grows past that, split it by **behaviour**: each new
file holds one group of things that change for the same reason, and its name says what that
group does.

Never split by position or size. `core_1.py` / `core_2.py`, `part2.ts`, `utils.go`,
`helpers.php`, `common.ts` tell the reader nothing; the check (KR004) flags them.

Before splitting, list what the file actually does and group it:

```
parser.py (420 lines)
  reads the source file, knows which files to skip      -> source_files.py
  measures functions and nesting                        -> measurements.py
  judges names                                          -> naming.py
  keeps the debt ledger                                 -> baseline.py
  wires the steps and prints the report                 -> parser.py (entry point)
```

Each part must make sense read on its own, and imports should point one way (entry point ->
behaviours -> shared types), never in a circle.

---

# Variables

Variables should have the shortest possible lifetime.

Declare variables immediately before use.

Do not keep variables alive across unrelated logic.

Avoid mutable state.

Avoid reassigning variables unless necessary.

Prefer immutable transformations.

---

# Comments

Assume comments are failures of naming.

Never explain what the code is doing.

Instead, improve:

* naming
* structure
* decomposition

Comments are only allowed for:

* business rationale
* architectural decisions
* non-obvious constraints
* external limitations

---

# Conditionals

Conditionals should be simple.

Replace complex conditions with well-named functions.

Instead of:

```
if (A && !B && C || D)
```

prefer:

```
if shouldRetryRequest(...)
```

The function name should explain the condition.

---

# Loops

Loops should perform one operation.

If a loop contains:

* multiple responsibilities
* nested branching
* validation
* persistence
* transformations

extract those behaviors.

---

# Error Handling

Keep the happy path visually obvious.

Handle failures immediately.

Return early on invalid input.

Avoid wrapping the entire function inside a giant try/catch.

Do not hide errors.

---

# Architecture

Separate:

* domain logic
* infrastructure
* transport
* persistence
* presentation

Never allow business rules to depend directly on infrastructure.

Dependencies should point inward.

---

# Complexity Limits

Avoid:

* long functions
* deep nesting
* giant switch statements
* giant if/else chains
* magic values
* duplicated logic
* hidden state
* mutable global state

Extract before complexity grows.

---

# Design

Prefer:

* composition
* small modules
* explicit dependencies
* dependency injection where appropriate

Avoid introducing design patterns unless they simplify the code.

Do not create abstractions for hypothetical future requirements.

---

# Readability Test

Every top-level function should be understandable in under 15 seconds.

A reader should understand **what happens** without opening helper functions.

Helper functions contain implementation details.

---

# Output Requirements

Before producing code, internally verify:

* Does every function have one responsibility?
* Does every function stay at one abstraction level?
* Can nesting be reduced?
* Can anything be extracted?
* Are names descriptive?
* Can the happy path be understood immediately?
* Are implementation details hidden?
* Is every helper function named after its intent?
* Would another senior engineer immediately understand this code?

If any answer is "No", refactor before returning the final solution.

Never optimize for fewer lines of code.

Always optimize for readability.
