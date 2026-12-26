# Notifications

The manager can tell you on Telegram, or through a webhook, when an instance needs attention. A superadmin turns this on under **Settings → Notifications**. It is off by default and applies to all instances.

## Messages

| Message | Webhook `event` | Sent when |
|---|---|---|
| Instance crashed | `instance.crashed` | An instance crashed and is restarted automatically. At most once an hour per instance. |
| Instance stays down | `instance.down` | The automatic restarts did not help, or the instance could not be started together with the manager. |
| WhatsApp logged out | `device.logged_out` | A device that was logged in is found logged out in 3 checks in a row, one minute apart. |
| WhatsApp disconnected | `device.disconnected` | The same, but the device is still paired and has only lost its connection. |
| Problem solved | `instance.recovered`, `device.connected` | A reported instance ran for 10 minutes without a crash, or a reported device is connected again. |

Stopping or restarting an instance yourself sends nothing. Logging a device out yourself does, because the manager cannot tell the difference. The manager remembers which devices were logged in, so it also notices a logout that happened while it was off.

## Telegram

1. Create a bot with [@BotFather](https://t.me/BotFather) and copy its token.
2. Send your bot any message, or add it to a group. A bot cannot write to you first.
3. Open `https://api.telegram.org/bot<token>/getUpdates` and copy `chat.id`. The ID of a group is negative.
4. Enter both on the settings page, save, and choose **Send test message**.

## Webhook

The manager sends a `POST` with a JSON body. Any `2xx` answer counts as received; redirects are not followed.

```json
{
  "event": "instance.crashed",
  "text": "⚠️ Instance \"sales\" crashed. The manager is restarting it.",
  "time": "2026-01-01T08:00:00Z",
  "instance": { "id": 1, "key": "ZO8AOE3D", "name": "sales" },
  "reason": "exit status 1: failed to connect to database"
}
```

`device.*` events have `devices` instead of `reason`: a list of `{ "id", "phone", "name" }`. New fields and events may be added.

## Good to know

- A failed message is tried again after 5 seconds, 30 seconds and 2 minutes, and then dropped. Messages that wait while the manager stops are dropped too. The settings page shows the last result.
- **Nothing is sent when the manager or its server is down.** Let an uptime service outside the server watch `/api/ready`.
- Messages contain instance names, phone numbers, and for a crash the last error line of the instance's log, or its last line when there is no error. Choose a chat and webhook where that is fine.
- The bot token and webhook URL are stored in `gowa.db`, so they are part of your backups. The UI, the API, and the log never show them.
