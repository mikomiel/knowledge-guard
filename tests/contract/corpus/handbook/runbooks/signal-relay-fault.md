---
id: runbook.signal-relay-fault
title: Berth lights stay red
status: active
---

# Berth lights stay red

Use this runbook when the lamps at a berth show steady red and the control room
did not ask for it. ADR-0007 says why the box does this by itself. Read ADR-0007
once before your first shift, because ADR-0007 also lists what the box cannot do.

## Check the link

Ask the box for its state from the maintenance laptop:

```sh
# the box answers with one line
relayctl state --berth north
```

An answer with `link=down` means that the control room is silent. The lamps are
then red on purpose, as ADR-0007 demands.

## Read the log

The log has one line for each command. A healthy log looks like this:

~~~text
# berth north, last three commands
12:00:02 green
12:00:04 green
12:00:06 green
~~~

A box with old firmware prints a header first:

    # firmware older than two years
    12:00:02 green

## Restart the box

1. Tell the captain of the next ferry to hold outside the harbour.
2. Pull the plug, wait 20 seconds, and push it back.
3. Wait for two green flashes.

If the red light returns within an hour, replace the box. Do not bridge the
contacts: ADR-0007 forbids it, and the review of ADR-0007 confirmed that rule.
