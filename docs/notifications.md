# Notifications

![Notifications](images/notifications.webp)

The server should tell you about trouble before you find it yourself. All messages are behind the bell at the top right; "All notices on a page" there shows them with filters. This guide is about getting them on your phone or by mail.

## Set up a service

1. Open Settings, Notifications, and click on a service under "Where to".
2. Fill in what it asks, as in the table below.
3. Choose **"Send a test"**, and look whether the message arrived. Then "Save".
4. In the table "What", tick which messages it gets.

| Service | What you need |
|---|---|
| Email | Your mail service and an app password. Gmail, iCloud and Yahoo don't take your usual one: you make one in your account there. Outlook often refuses programs |
| ntfy | A topic, on ntfy.sh or your own server. On a public server, anybody who guesses the topic reads along, so choose a long one. Enter the same in the app |
| Telegram | A bot: write `/newbot` to @BotFather, and enter the token. Then "Find the chat", and write anything to your bot |
| Discord, Slack | The address of a webhook, which you make for a channel. Whoever has it can write there |
| Pushover | The token of an application, and your user key |
| Gotify | The address of your server, and the token of an application |
| Bark, Prowl, Pushbullet, Join | The key that the app or its page shows |
| Pushplus, ServerChan | The token or key of your account |
| A web address | Gets each message as JSON, for your own programs such as Home Assistant |

You can use several, and one kind more than once. Two different ways are best, such as mail and an app: then one of them can fail.

## What is told

| Messages | Examples |
|---|---|
| Urgent | A disk failed, a pool lost a drive |
| Warnings | A drive is getting worse, a backup failed, storage is nearly full |
| Notes | Something finished |
| Updates | Of the system, of plugins, of containers, each on its own |
| Report on the array | How it is, daily, weekly or monthly. If all is well, it only goes to services that are ticked here. If something is wrong, it also goes where such messages go |

- **Also say when something is in order again** ends the worry about an earlier message.
- **Send only the title of a message** keeps details, such as names of shares, away from the service.
- **Quiet hours:** only urgent messages are sent in them. The others follow afterwards.

## Pop-ups

While the pages are open, new messages appear in a corner. "Pop-ups" says where and for how long, and the table "What" says which.

## If nothing arrives

- The service's row says since when nothing could be sent, and why. "Test" tries it again.
- **Mail:** look into the spam folder. A wrong password is usually the normal one instead of an app password.
- **Telegram:** you have to write to the bot first. Bots can't begin.
- **No internet:** messages stay behind the bell. For a proxy, see [Network](network.md).
- Tools, Look for problems warns if no way is set up at all.

## For your own programs

"A web address" sends each message with POST as JSON, with `server`, `level` (`urgent`, `warning` or `note`), `title`, `text`, `do` (what helps), `over` (it's in order again), `sort` and `time`. Empty ones can be missing. A token is sent as `Authorization: Bearer …`. Send a test to see how it looks. Scripts can tell you when they fail: see [Scripts and schedules](scripts.md).
