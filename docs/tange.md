# Unlock with TangE

[TangE](https://github.com/pingpongshow/TangE) turns a small ESP32 board into a Tang server. Encrypted storage then opens by itself at home, and a stolen server stays locked elsewhere. It's free and open source, and needs no cloud and no internet.

**TangE never has the key to your storage.** It does half of a sum, and only your server can finish it. TangE decides whether to answer or to refuse. After every restart or power cut it refuses until you approve, with its password or a paired phone.

**TangE is new.** Setting it up from a phone, unlocking, and refusing after a restart were tested over real Wi-Fi on one ESP32 board. Check-ins were tested with TangE's program on a computer. Other chips haven't been tried on a board. Keep the passphrase of your storage: it always works, also without TangE.

## What you need

- A board with an ESP32, ESP32-S2, S3, C3, C5 or C6 and at least 4 MB of flash. TangE's page lists [what was tested on which](https://github.com/pingpongshow/TangE#chips).
- The file for that chip from [TangE's releases](https://github.com/pingpongshow/TangE/releases). Writing it erases the board.
- Encrypted storage on this server. See [Storage](storage.md).

## Set it up

1. Write TangE to the board and connect it to your Wi-Fi, as [its instructions](https://github.com/pingpongshow/TangE#installing) say.
2. Give the board a fixed address in your router. The server remembers it.
3. On TangE's page, pair your phone and make a backup. Keep both the backup and its password away from this server.
4. On TangE's page, add this server. It shows an address, `http://ADDRESS/s/ID`, and a heartbeat secret. The secret is shown only once, so leave that page open.
5. In ArkNAS, open Settings, Encryption keys, "Set one up". Give it a name such as `tange`, with small letters, digits and hyphens. Under "Tang server" enter that address with its `/s/ID`.
6. Press "Test the connection". Compare the key with the thumbprint that TangE shows for this server. Confirm it only if both are the same.
7. Enter the heartbeat secret and the passphrase of the storage, and press "Set it up". Do this within 10 minutes. After that TangE only answers a server that checks in.
8. Set up a second way as well, such as a USB stick that you keep elsewhere.

Under Encryption keys it then says "TangE answers".

On the command line it's `arknas key add NAME --helper http://ADDRESS/s/ID`. It shows the fingerprint. Repeat it with `--fingerprint` once you have compared that.

## Check-ins

ArkNAS tells TangE once a minute that this server is here, for as long as it runs and its storage was unlocked. If TangE hears nothing for a while, 15 minutes unless you change it there, it refuses the server until you approve. So a server that was carried away stays locked, even if it comes back into your network.

- **Every check-in is proved** with the heartbeat secret, in both directions. Nobody else can check in for this server or pretend to be TangE.
- **The secret is locked away.** The boot stick has it only in a form that can't be read without TangE's help. After a start, check-ins begin once TangE has helped to unlock.
- **A server that was off for longer than TangE's limit** needs your approval too, for example after a long power cut.
- **You get an alert** when TangE waits for your approval, or hasn't answered for 5 minutes.

TangE also has a shared address without `/s/`. That works with every Tang client, but has no check-ins, so TangE doesn't notice an absence. If you set it up like that before, remove the way and set it up again with the server's own address.

## Lock when TangE is silent

Open storage stays open when TangE can't be reached. It's locked only when the server restarts or goes off. That's how it starts out, and it suits most homes.

If you want more, choose "Lock …" next to the way, and a time from 10 minutes to 7 days. When TangE hasn't answered for that long, the server restarts. That ends containers, virtual machines and transfers cleanly, takes the keys out of memory, and leaves the storage locked until TangE helps or you enter the passphrase.

- **It helps** if somebody carries the server away while it's running, for example on a battery.
- **The price:** a broken router or a Wi-Fi outage is enough to lock it as well. Choose a time that is longer than those last for you.
- **You are told first:** the alert after 5 minutes says when the server will restart. Until then you can choose another time or "never".
- **It waits** while a disk or pool is being changed, and for the end of a parity check or rebuild unless you choose otherwise.
- **TangE waiting for approval counts as an answer.** It doesn't lock anything.
- **It doesn't lock again** if you open the storage with the passphrase while TangE is still away. TangE has to answer once first.
- **With several TangEs,** all of those with a time must have been silent for theirs.

On the command line it's `arknas key lock NAME MINUTES`, or `never`.

## After a power cut

| What restarted | What happens |
|---|---|
| Only the server, for less than TangE's limit | TangE answers, and the storage opens by itself |
| Only the server, for longer | TangE refuses until you approve this server on its page |
| TangE, or both | TangE refuses. Open its page on your phone and tap "Open TangE". The server tries again every 30 seconds |

Until then, shares, containers and virtual machines on encrypted storage wait. The page Main says so, and also takes the passphrase. It says "it isn't there" both when TangE refuses and when it can't be reached.

**From away:** TangE's page is only in your home network, so connect with a VPN first. Try beforehand whether yours works while the storage is still locked. Never open TangE to the internet.

## When something changes

- **TangE is off or unreachable:** storage that is open stays open, unless you chose a time to lock it. The next start needs another way or the passphrase.
- **TangE is lost or broken:** unlock with the passphrase. Then restore TangE's backup to a new board at the same address. Or remove the way under Encryption keys and set up a new one.
- **TangE was stolen:** remove its way, and set up a new one with a new TangE. Don't restore the backup, because it has the same keys.
- **The address changed:** remove the way and set it up again.
- **You made a new heartbeat secret on TangE's page:** remove the way and set it up again with it.

What TangE protects against, and what it doesn't, is on [its security page](https://github.com/pingpongshow/TangE/blob/main/SECURITY.md).
