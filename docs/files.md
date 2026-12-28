# Files

![Files](images/files.webp)

The folder at the top right of every page opens Files. It shows everything on your storage: shares, single disks, pools and other drives. Only administrators can use it, as it doesn't ask for the rights of a share.

**There is no recycle bin.** What you remove here is gone, unless a snapshot or a backup has it.

## Find your way

- The **places** on the left are shares, pools, disks and other drives. "Pin to places" in a folder's menu adds your own. They're kept in this browser only.
- **Tabs** each keep their own folder. "Two folders" shows two beside each other, for copying from one to the other.
- **Type a path:** press Ctrl L or `/`, or double-click the path. It's completed as you type.
- **Show only names with …** shortens the list of this folder. "Search below" looks in all folders below it too, for words or a pattern such as `*.mkv`.
- **Text in the files** searches inside files with text, up to 64 MB each. A hit opens the file at its line.

Work with shares under "Shares", not on the single disks. **Never copy a file from a disk into the share it belongs to:** it's the same file, and it can overwrite itself.

## Copy, move and rename

1. Choose files. Ctrl or ⌘ with a click adds one, Shift with the arrow keys several in a row, and "Choose by a pattern …" all that fit.
2. Take "Copy to …" or "Move to …" in the menu, or Ctrl X or C and then Ctrl V in the other folder. That works between tabs too.
3. If something is there already, choose: replace it, leave it out, or keep both.

Copying and moving go on when you close the page. It's listed with its speed and the time left, and earlier work stays listed. The last rename or move can be put back with "Undo" or Ctrl Z, as long as nothing has changed the files since.

A warning names containers and machines that use the files. Stop those first, or they can lose data.

To bring files from your computer, drop them into the folder or choose "Send files here …". Keep the page open until they're sent. For very many, a share is quicker.

## Look at files and change them

Pictures, films, music, PDFs and text open in the browser, as far as it knows the format. Pictures and films have small previews, also WebP, TIFF and camera RAW.

Text files can be edited, with colours for code, line numbers, and find and replace (Ctrl H).

## Archives

| Task | How |
|---|---|
| Look into one | "Look inside …". Nothing is unpacked for that |
| Unpack | All of it, or only what you choose inside |
| Make one | "Pack as an archive …": ZIP for every computer, 7z for the smallest, tar for Linux and Macs |

ZIP, 7z, RAR, tar and others can be unpacked; RAR can't be made. Archives with a password can't be unpacked here.

## Files that are there twice

"Files that are there twice" compares the content, so other names don't matter. Then choose which copies go, such as "Choose all but the oldest", and "Remove the chosen ones …". Look through the list first: programs may need both.

## Earlier versions

If the files are on a ZFS pool with snapshots, a file's details show "Versions before". "Look in the snapshots" finds them, and "Put back …" brings one back. How to make snapshots is in [Storage](storage.md).

## Who may do what

"Owner and rights …" in the menu changes them for what is chosen, and for everything in a folder if you want.

- **Repair the rights** makes files usable by everybody who may use the share. It helps when somebody can see a file but not change or delete it.
- **Don't repair the folders of containers,** such as `appdata`. Programs need their own owners there and may not start afterwards.

A folder's details also say who can reach it over SMB and NFS, with a link to the share's settings.

## Keys

`?` shows them all.

| Key | What it does |
|---|---|
| Enter, Backspace | Open, and go up one folder |
| Space, Ctrl A, Escape | Choose, choose all, choose none |
| Ctrl X, C, V | Cut, copy, paste |
| Ctrl Z | Put back the last rename or move |
| Ctrl L or `/` | Type a path |
| F2, Delete | Rename, remove |
