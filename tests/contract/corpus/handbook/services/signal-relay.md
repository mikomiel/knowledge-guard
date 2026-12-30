---
id: service.signal-relay
title: Relay box service
status: active
aliases: [signal-relay.toml]
---

# Relay box service

A small program runs on every relay box. It was built after ADR-0007, and each
change to it must be checked against ADR-0007.

## Settings in `signal-relay.toml`

The program reads `signal-relay.toml` once, when it starts:

```toml
# seconds between two repeats
repeat = 2
# seconds of silence before steady red
silence = 90
```

A value outside the limits of ADR-0007 stops the start, and the lamps go red.

## Monitoring

The program writes a heartbeat each minute. The control room raises an alarm
after three missing heartbeats.

## Owners

The harbour technicians own the box. The software group owns the program and
answers questions about ADR-0007.
