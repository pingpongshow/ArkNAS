# Unlock with TangE

[TangE](https://github.com/pingpongshow/TangE) turns a small ESP32 board into a Tang server. Encrypted storage then opens by itself at home, and a stolen server stays locked elsewhere. It's free and open source, and needs no cloud and no internet.

**TangE never has the key to your storage.** It does half of a sum, and only your server can finish it. TangE decides whether to answer or to refuse. After every restart or power cut it refuses until you approve, with its password or a paired phone.

**TangE is new.** It has been tested on a computer, in an emulator and on one ESP32 board over USB, but not yet over real Wi-Fi. Other chips haven't been tried on a board. Keep the passphrase of your storage: it always works, also without TangE.

## What you need

- A board with an ESP32, ESP32-S2, S3, C3, C5 or C6 and at least 4 MB of flash. TangE's page lists [what was tested on which](https://github.com/pingpongshow/TangE#chips).
- The file for that chip from [TangE's releases](https://github.com/pingpongshow/TangE/releases). Writing it erases the board.
- Encrypted storage on this server. See [Storage](storage.md).

## Set it up

1. Write TangE to the board and connect it to your Wi-Fi, as [its instructions](https://github.com/pingpongshow/TangE#installing) say.
2. Give the board a fixed address in your router. The server remembers it.
3. On TangE's page, pair your phone and make a backup. Keep both the backup and its password away from this server.
4. In ArkNAS, open Settings, Encryption keys, "Set one up". Under "Tang server" enter the shared address, `http://ADDRESS`. TangE's page shows it under "Without the absence check".
5. Press "Test the connection". Compare the key with the thumbprint shown there. Confirm it only if both are the same.
6. Enter the passphrase of the storage, and press "Set it up".
7. Set up a second way as well, such as a USB stick that you keep elsewhere.

**Use the shared address for now.** TangE can also give a server an address of its own, `http://ADDRESS/s/ID`, and refuses it after an absence. That needs regular check-ins, which ArkNAS doesn't send yet. With such an address, unlocking stops working 10 minutes after you add the server.

So for now TangE doesn't notice that a server was away. While TangE is on and approved, it answers a stolen server that is back in your network.

## After a power cut

| What restarted | What happens |
|---|---|
| Only the server | TangE answers, and the storage opens by itself |
| TangE, or both | TangE refuses. Open its page on your phone and tap "Open TangE". The server tries again every 30 seconds |

Until then, shares, containers and virtual machines on encrypted storage wait. The page Main says so, and also takes the passphrase. It says "it isn't there" both when TangE refuses and when it can't be reached.

**From away:** TangE's page is only in your home network, so connect with a VPN first. Try beforehand whether yours works while the storage is still locked. Never open TangE to the internet.

## When something changes

- **TangE is off or unreachable:** nothing happens to storage that is open. ArkNAS never locks it for that. Only the next start needs another way or the passphrase.
- **TangE is lost or broken:** unlock with the passphrase. Then restore TangE's backup to a new board at the same address. Or remove the way under Encryption keys and set up a new one.
- **TangE was stolen:** remove its way, and set up a new one with a new TangE. Don't restore the backup, because it has the same keys.
- **The address changed:** remove the way and set it up again.

What TangE protects against, and what it doesn't, is on [its security page](https://github.com/pingpongshow/TangE/blob/main/SECURITY.md).
