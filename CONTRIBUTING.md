# Contributing

## Rules that protect the project

1. **Don't decompile, disassemble or trace Unraid's closed programs.** Work only from published source, public documentation, and the behaviour of files and disks. Say where each format detail came from.
2. **Don't add Unraid's logos, artwork or web interface code.**
3. **Never add files from a real server**, even your own. Use `cmd/mkarray` or invented data. The same goes for planning papers, screenshots and sample pages: the privacy check refuses them.
4. Code that reads disks must never open them for writing. Changes to `internal/guard`, `internal/parity`, `internal/superblock`, `internal/settings`, `internal/stick`, `internal/bundle`, `stick/init` or `os/image/initramfs` need review by someone other than the author.
5. AI-written code is welcome, but you must understand it and take responsibility for it.

## Translate the pages

The pages are written in English. A language is one file in `web/ui/src/languages`, with each English text and what it is there. `{0}` and `{1}` stand for names, numbers or links, and can be in another order. `go run ./web/build words de` says what German lacks and which of its texts aren't used any more; without a language it lists all texts. A text that is missing is shown in English.

For a new language, add its file and one entry each in `languages` and `load` of `web/ui/src/words.ts`, then run `go run ./web/build`. You can correct a text in the same file. The first translations were made by a computer, so corrections from people who speak the language are welcome.

## Sign your work

Add a `Signed-off-by` line with `git commit -s`. It confirms the [Developer Certificate of Origin](https://developercertificate.org/): you have the right to submit the work, and you followed rule 1. You keep your copyright.

Git publishes the name and email address in your commits for good. Use your host's private no-reply address if you don't want yours public.

## Before every push

```
cp scripts/pre-push .git/hooks/pre-push   # once: runs the privacy check before each push
test/run.sh
```

**Keep a private word list** at `private/terms.txt`, one entry per line: your server's name, address, drive serial numbers, share names, email and user names. Git ignores that folder. The privacy check searches for every entry, alongside general patterns such as addresses, keys and serial numbers.

If it finds something harmless, reword it, or add the exact text to `privacy-allow.txt` and explain why in review.
