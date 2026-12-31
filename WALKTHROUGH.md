# Walkthrough: check I understand it

Answer these without looking at the code. Then check against the code and the running demo.

1. Click "Restart" and wait for `inst-blue-001`. Then do this, waiting for each step to finish: deploy "Version 2 greeting"; click "Rollback" while the Watching pill is still counting; deploy "Failing health (500)"; click "Reset" and deploy "Version 2 greeting" again. What `instance_id` does each of the three deploys get, colour and number, and why? Which rows are left right after the last deploy, and what is each one's phase?
2. "Version 2 greeting" is live as `inst-green-002`, `inst-blue-001` is the standby, and the Watching pill shows about 5s. You deploy "8 s warm-up" now. Which app containers exist while the bar is on the health stage, and what colour is the new one? What happens to `inst-blue-001` at the moment the pill runs out, and which containers are left a few seconds after the bar turns red? Explain each answer.
3. With Auto off, set `latency_ms` to 5000 in the editor and deploy it. Once it is live, click "Send one request" and, straight after, "Deploy" the same text again. When that deploy completes, click "Send one request" and, straight after, "Rollback" and "Confirm". For each of the two requests, which instance was it sent to, what HTTP status does the client get, and why?
