# Envelope Protocol

Autopilot runtime enforces a strict JSON envelope protocol.

## Allowed Envelope Types

## Final

```json
{"type":"final","content":"..."}
```

## Tool Call

```json
{"type":"tool_call","id":"call_1","name":"rg_search","args":{"pattern":"TODO"}}
```

## Tool Result (runtime-generated)

```json
{"type":"tool_result","id":"call_1","name":"rg_search","result":{"matches":[],"truncated":false}}
```

## Validation Rules

- message must be exactly one JSON object
- `type` is required
- unknown `type` is rejected
- required fields per envelope shape must exist
- `args` and `result` must be JSON objects
- trailing text/multiple JSON payloads are rejected

## Tool Call Rules

- tool name must exist in runtime registry
- tool name must be in current agent allowlist
- args are normalized and validated before execution

## Error Handling

On invalid protocol output, runtime emits status/error signals and follows configured retry/failover safeguards.

## Provider-Side Constraints

Where supported (OpenAI/OpenRouter), runtime can request strict structured output constraints via response format schema to improve envelope compliance.

