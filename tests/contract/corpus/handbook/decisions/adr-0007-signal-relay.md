---
id: decision.signal-relay
title: Signal relay on the pier
status: active
source_class: curated
aliases:
  - ADR-0007
---

# Signal relay on the pier

This record is ADR-0007. It explains why every pier has its own relay for the
berth lights.

## Context

The berth lights got their commands from the control room over one radio link.
In heavy rain the link dropped, and a ferry had to wait outside the harbour
until somebody walked to the lamp post with a torch.

## Decision

Each pier gets a small relay box. The box keeps the last valid command and
repeats it to the lamps every two seconds. When the control room is silent for
90 seconds, the box switches the lamps to steady red.

## Consequences

- A captain always sees a defined light, also when the radio link is down.
- The crew has one more device to inspect each month.
- The control room can no longer dim the lamps from a distance.

## Rejected options

A second radio link was cheaper, but both links would fail in the same storm.
A cable under the harbour basin needed a permit that takes two years.
