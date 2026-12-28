# UPS: a battery for power cuts

A UPS keeps the server running for some minutes without power. ArkNAS watches it and switches the server off in order before the battery is empty.

## Set it up

1. Connect the UPS with its USB cable, not only with the power cable.
2. Open Settings, UPS. If it says that one is connected by USB, choose "Use it". Otherwise choose "Connected to this server by USB".
3. Save. The page then shows the charge, the load and how long the battery lasts.

If it isn't found, choose another kind, such as "Simple ones of many makers (Megatec, Voltronic)". Most others work with the usual one.

**The UPS is on another device?** Choose "Connected to another computer that runs NUT", such as a Synology or QNAP server or another ArkNAS server, or one that runs apcupsd, and enter its address.

## When the server switches off

| Limit | As it comes |
|---|---|
| The battery's charge is down to | 30 % |
| The battery lasts only for | 5 minutes |
| There has been no power for | off |

What is reached first counts, and 0 turns a limit off. If the UPS itself says that its battery is low, the server always shuts down.

Leave enough time: containers, machines and the array can take some minutes to end. "What would happen if the power failed now?" on the page goes through it with today's values.

If the power comes back before a limit is reached, nothing else happens.

## Start again when the power is back

1. In the computer's BIOS, set that it starts when power returns. It's often called "Restore on AC power loss".
2. Tick "Switch the UPS off at the very end". Otherwise the server never loses power if it returns early, and stays off.

Everything on the UPS then loses its power for a moment, also your router if it's connected there. Not every UPS can do that.

## Other computers on the same UPS

"Let other computers in the network ask this server" lets them shut down in time too. They connect with NUT to this server, port 3493, and the UPS is called `ups`. They can only read.

## Test it

- **Test the battery:** "Test it …" lets the UPS run on its battery for some seconds. A worn battery can cut the power, so do it when nothing important runs.
- **Once for real:** pull the plug of the UPS from the wall. You should get a message at once.

Batteries last about three to five years. The page and a message say when the UPS calls its own worn out. "Last power failures" lists how long each one was and how far the charge went down.

Encrypted storage stays locked after a power cut until it's opened: see [Unlock with TangE](tange.md) and "Unlock encrypted storage at start" in [Storage](storage.md).
