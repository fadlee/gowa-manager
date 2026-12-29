# Gowa CLI Flags Documentation

This application is from clone https://github.com/aldinokemal/go-whatsapp-web-multidevice

## Usage
```bash
gowa rest [flags]
```

## Available Flags

### Required Flags (Configurable via UI)

#### Account Validation
- **Config key**: `accountValidation`, passed as the environment variable `WHATSAPP_ACCOUNT_VALIDATION`
- **Default**: `true`
- **Description**: Enable or disable account validation. GOWA v10.6.0 removed this setting and its `--account-validation` flag: newer versions ignore the variable, but do not start with the flag, so do not add it to `args`.
- **UI**: Toggle switch

#### Basic Authentication
- **Flag**: `-b, --basic-auth <username:password>`
- **Multiple**: Yes (comma-separated pairs)
- **Description**: Basic auth credentials for API access
- **Example**: `--basic-auth=user1:pass1 --basic-auth=user2:pass2`
- **UI**: Dynamic list with username/password inputs

#### OS Name
- **Flag**: `--os <string>`
- **Default**: `"GowaManager"`
- **Description**: Custom OS name identifier
- **Example**: `--os="Chrome"`
- **UI**: Text input field

#### Webhooks
- **Flag**: `-w, --webhook <url>`
- **Multiple**: Yes
- **Description**: Forward events to webhook URLs
- **Example**: `--webhook="https://api.example.com/webhook"`
- **UI**: Dynamic list with URL inputs

### Additional Flags

#### Auto Mark Read
- **Flag**: `--auto-mark-read <true/false>`
- **Description**: Automatically mark incoming messages as read
- **Example**: `--auto-mark-read=true`
- **UI**: Toggle switch

#### Auto Reply
- **Flag**: `--autoreply <string>`
- **Description**: Automatic reply message for incoming messages
- **Example**: `--autoreply="Don't reply this message"`
- **UI**: Text input field

#### Base Path
- **Flag**: `--base-path <string>`
- **Description**: Base path for subpath deployment
- **Example**: `--base-path="/gowa"`
- **UI**: Text input field

#### Debug Mode
- **Flag**: `-d, --debug <true/false>`
- **Description**: Enable debug logging
- **Example**: `--debug=true`
- **UI**: Toggle switch

#### Webhook Secret
- **Flag**: `--webhook-secret <string>`
- **Default**: `"secret"`
- **Description**: Secret key to secure webhook requests
- **Example**: `--webhook-secret="super-secret-key"`
- **UI**: Password input field

#### Webhook Events
- **Flag**: `--webhook-events <string>`
- **Default**: empty (all events are forwarded, except `device.qr`)
- **Description**: Comma-separated whitelist of events forwarded to webhooks (config key: `webhookEvents`, a string array). Requires a GOWA version that supports the flag. `device.qr` (v10.10+) contains the live login code and is only sent when listed; `chat.archive` needs v10.11+.
- **Example**: `--webhook-events="message,message.ack,group.participants"`
- **UI**: "All events / Only selected" toggle under Webhooks; "Only selected" shows events as chips grouped by category, with per-group All/None

#### Webhook Ignore JIDs
- **Flag**: `--webhook-ignore-jids <string>`
- **Default**: empty (no chat is ignored)
- **Description**: Comma-separated chats or senders whose events are not sent to webhooks (config key: `webhookIgnoreJids`, a string array). An entry starting with `@` is a wildcard (`@g.us` all groups, `@s.whatsapp.net` all personal chats, `@lid`); any other entry is an exact JID. Combines with the event filter. Requires a GOWA version that supports the flag.
- **Example**: `--webhook-ignore-jids="@g.us,628123456789@s.whatsapp.net"`
- **UI**: "Ignored chats" list under Webhooks, with quick-add buttons for the wildcards

#### Webhook Include Outgoing
- **Flag**: `--webhook-include-outgoing <true/false>`
- **Default**: `false`
- **Description**: Also send messages sent through GOWA's API to webhooks, as `message` events with `is_from_me: true` and `source: "api"` (config key: `webhookIncludeOutgoing`). Only `true` is passed to GOWA, so older GOWA versions keep starting when it is off. Bots that reply to every message must skip `is_from_me: true` events.
- **Example**: `--webhook-include-outgoing=true`
- **UI**: Toggle switch under Webhooks

### System Flags (Not configurable via UI)

#### Port
- **Flag**: `-p, --port <number>`
- **Default**: `3000`
- **Description**: Port number (automatically managed by system)
- **Example**: `--port=8080`

#### Database URI
- **Flag**: `--db-uri <string>`
- **Default**: `"file:storages/whatsapp.db?_foreign_keys=on"`
- **Description**: Database connection string

#### Database Keys URI
- **Flag**: `--db-keys-uri <string>`
- **Description**: Separate database for keys storage

## UI Implementation

The GowaManager provides an intuitive web interface for configuring these flags:

### Flag Configuration Mode
- **Toggle Switch**: For boolean flags (account-validation, auto-mark-read, debug)
- **Text Inputs**: For string values (os, auto-reply, base-path, webhook-secret)
- **Dynamic Lists**: For multiple values (basic-auth pairs, webhooks)
- **Password Fields**: For sensitive data (passwords, secrets)

### JSON Configuration Mode
- Advanced users can directly edit the JSON configuration
- Supports all flags plus custom environment variables
- Real-time validation

## Example Configurations

### Basic Setup
```json
{
  "args": ["rest", "--port=PORT"],
  "flags": {
    "os": "GowaManager",
    "debug": false
  }
}
```

### Production Setup with Webhooks
```json
{
  "args": ["rest", "--port=PORT"],
  "flags": {
    "os": "ProductionServer",
    "basicAuth": [
      {"username": "admin", "password": "secure123"},
      {"username": "api", "password": "api-key-456"}
    ],
    "webhooks": [
      "https://api.company.com/whatsapp-webhook",
      "https://backup.company.com/webhook"
    ],
    "webhookSecret": "super-secret-production-key",
    "autoMarkRead": true,
    "basePath": "/whatsapp"
  }
}
```

### Development Setup
```json
{
  "args": ["rest", "--port=PORT"],
  "flags": {
    "accountValidation": false,
    "os": "DevEnvironment",
    "debug": true,
    "autoReply": "This is a development bot - messages may not be processed",
    "webhooks": ["http://localhost:3001/webhook"]
  }
}
```

## CLI Command Generation

Based on the configuration above, the system automatically generates the appropriate CLI commands:

### Basic Setup Command
```bash
gowa rest --port=3000 --os=GowaManager
```

### Production Setup Command
```bash
gowa rest --port=3000 \
  --os=ProductionServer \
  --basic-auth=admin:secure123 \
  --basic-auth=api:api-key-456 \
  --webhook=https://api.company.com/whatsapp-webhook \
  --webhook=https://backup.company.com/webhook \
  --webhook-secret=super-secret-production-key \
  --auto-mark-read=true \
  --base-path=/whatsapp
```

### Development Setup Command
```bash
WHATSAPP_ACCOUNT_VALIDATION=false gowa rest --port=3000 \
  --os=DevEnvironment \
  --debug=true \
  --autoreply="This is a development bot - messages may not be processed" \
  --webhook=http://localhost:3001/webhook
```
