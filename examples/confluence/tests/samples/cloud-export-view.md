## Overview

The booking API lets a team reserve a meeting room for a time slot. It follows the [Specifications](https://example.atlassian.net/wiki/spaces/ROOMS/pages/101/Specifications); questions go to @Alice Martin.

> **Info: Version 2**
>
> Version 1 stops on 31 Mar 2027.

### Endpoints

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/rooms` | Lists the rooms and their capacity. |
| `POST` | `/bookings` | - Books a slot.<br>- Refuses an overlap with [409]. |
| All paths start with `/api/v2`. |  |  |

### Example

**Book a room**

```bash
curl -X POST https://rooms.example.net/api/v2/bookings \
  -H 'Content-Type: application/json' \
  -d '{"room": "R-12", "from": "2027-01-04T09:00:00Z", "to": "2027-01-04T10:00:00Z"}'
```

The response holds the booking:

```javascript
{
  "id": "B-2041",
  "room": "R-12",
  "status": "confirmed"
}
```

### Rules

1. A slot lasts **15 minutes** or a multiple of it.
2. A booking can be *moved* until it starts:
   - by its owner;
   - by a ~~manager~~ room administrator.
3. Cancelling frees the room at once.

![Booking states](https://example.atlassian.net/wiki/download/attachments/102/booking-states.png?version=1&modificationDate=1766050000000&cacheVersion=1&api=v2)

### Open tasks

- [x] Publish the OpenAPI description ✅
- [ ] Document the rate limits, tracked in [ROOM-128](https://example.atlassian.net/browse/ROOM-128)

**Error codes**

`409` means the slot overlaps another booking; `422` that it does not start on a quarter hour.

Characters such as \* \_ \[ \] and \<br> stay literal, and so does a line starting with a number:

2027\. The year version 1 stops.

---

#rooms on chat, > 20 people per room.
