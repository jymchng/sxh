# What `-p` prints when the API refuses the request (D346-20)

`outputs.txt`: the stub answered the main call with the status and body
below, `CLAUDE_CODE_MAX_RETRIES=0`. Standard output and exit status per
case:

| Case | Body | 2.1.346 prints |
|---|---|---|
| 403-ip | `{"type":"error","error":{"type":"permission_error","message":"Your IP address is not allowed to access this API."}}` | `API Error: 403 Your IP address is not allowed to access this API.` |
| 403-ip, 2.1.345 | the same | `Failed to authenticate. API Error: 403 Your IP address …` |
| 403-key | `permission_error`, "This API key is not permitted to use this model." | `API Error: 403 This API key is not permitted to use this model.` |
| 403-plain | the text `Forbidden by the gateway` | `Failed to authenticate. API Error: 403 Forbidden by the gateway` |
| 403-openai-style | `{"error":{"message":"Your IP address is blocked by policy.","type":"forbidden","code":"ip_blocked"}}` | `Failed to authenticate. API Error: 403 Your IP address is blocked by policy.` |
| 403-message-only | `{"message":"blocked by policy"}` | `Failed to authenticate. API Error: 403 blocked by policy` |
| 403 of type `forbidden` | `{"type":"error","error":{"type":"forbidden","message":"Request not allowed"}}` | `Failed to authenticate. API Error: 403 Request not allowed` |
| 401-key | `authentication_error`, "invalid x-api-key" | `Invalid API key · Fix external API key` |
| 401-other | `authentication_error`, "The token has expired." | `Failed to authenticate. API Error: 401 The token has expired.` |

The rule of 2.1.346: the sign-in advice is dropped for a 403 whose body
has `error.type` `permission_error`, whatever its message says, and for
nothing else. Every case exits with status 1.
