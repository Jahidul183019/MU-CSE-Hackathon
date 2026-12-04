# ADR 0005: Hybrid attribution (rules generate and verify, the LLM interprets and explains); corrected readings
- **Status:** accepted
- **Decision:**
  - Rules generate candidate causes from change events on the *resolved* dependency path, never by name similarity.
  - Rules classify failures by `response_flags × reporter` and the field→counter mechanism map.
  - The Meta LLM interprets unstructured logs, commit intent and trace ownership, and writes the narrative with unknowns.
    Its output must pick from the rule-generated candidates and cite existing evidence IDs, or say "not proven" (NEEDS_REVIEW).
  - We use the Section 17 **corrected readings** (`fixtures/corrected/`) and show Part I values beside any number that differs.
- **Consequences:** an AI mistake cannot invent a cause. It can only rank, explain or abstain, and the operator corrects it (stored for R14).
