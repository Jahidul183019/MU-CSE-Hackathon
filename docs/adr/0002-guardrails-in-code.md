# ADR 0002: Guardrails are code outside the model; a prompt is not a guardrail
- **Status:** accepted
- **Context:**
  - The statement (§20) requires input, tool, output, policy and budget guardrails.
  - Scenario Q injects instructions into a commit message and a log line.
  - Scenario R feeds malformed or malicious model outputs.
- **Decision:** five Go layers wrap the Reasoning port.
  - **Input:** `UntrustedText`, delimited blocks, an injection detector that flags and records.
  - **Tool:** an allowlist, JSON-schema arguments, dry-run, idempotency key.
  - **Output:** schema parse; every evidence ID must exist; no probability fields.
  - **Policy:** the safety chain decides; the model cannot change autonomy.
  - **Budget:** steps, tool calls, tokens, wall clock, identical plans, actions per hour.

  Every rejection is a recorded event naming its layer.
- **Consequences:** the model can be swapped (Claude Haiku, rules, fault) without changing safety. Prompts are advisory only.
