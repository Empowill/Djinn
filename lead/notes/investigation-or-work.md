---
name: investigation-or-work
description: At each spawn, choose investigation or work by the output - knowledge goes to an investigation, which passes the planned work and holds for no branch nor check; what must merge is work
type: feedback
---

An investigation is not work with limits: it is a privilege, the fast lane. Its output is knowledge, a tilasm and a
question, never merged code, so Djinn lets it pass everything the code waits for:

- It is served before the planned work, with the investigators and the question workers (dispatch `ServedFirst`).
- On a full machine it takes the slot of a work task it pauses, one investigation at once on a machine of three
  slots or fewer, two above, mockups counted (`InvestigationCap`); only the machine's pressure or memory hold it.
- It starts on a red branch: neither its wish's red push checks, a merge in conflict and its repair, the merge
  freeze, nor a write scope holds it (`ChangesNoCode`, `pushHeld`).
- No commit check nor push check runs on its work, since Djinn never merges it; a gated command it runs itself is
  served first in the gate's queue (`Prior`).
- It may read the web, whatever the project's network says (W708).
- Once done, it holds no task that depends on it.

In return it is short: 25 minutes and $10 by default, then Djinn asks it to publish what it has; give `--minutes`
and `--max-budget-usd` for a longer one.

**Why:** the developer, Q76 (wish on a voice-based flow): an investigation is not only constraints but the right to
pass before the others, no gate, no wait on the project, built to be fast, a tilasm and memory as its whole output.
In that wish research went out as work by habit: W159, can we synthesise the developer's voice locally, waited in
the work queue for an answer that was pure knowledge.

**How to apply:** before each `djinn task spawn`, ask what the task leaves behind.
- Knowledge (a study, a comparison, an audit, "can we…", "why does…", a search for sources): `--kind investigation`.
  W159 was one.
- Something that must merge (code, a benchmark kept in the repository, a prototype the developer runs): work, with
  `--feedback` when the developer waits for it. W154, a benchmark whose code stays, rightly was work.
- Both: an investigation first, then the work its answer decides ([[planned-options]]).
- A design the developer reviews version after version is a mockup (`--kind mockup`), same lane.

Its prompt follows [[worker-prompts]] like any other.
