These rules apply to every room of the [Rooms](https://wiki.example.net/confluence/display/ROOMS/Rooms+Home) space. Last review: 10 Dec 2026.

## Slots

A slot starts on a quarter hour.
It lasts at most **4 hours**, except in the *Auditorium*.

> **Warning**
>
> Recurring bookings count each occurrence against the weekly quota.

### Quotas

| Team size | Hours per week |
| --- | --- |
| 1 to 5 | 10 |
| 6 or more | 20<br>*Raised on request.* |

### Conflicts

An overlapping request is refused, see [ROOM-42](https://jira.example.net/browse/ROOM-42) Refuse overlapping bookings [Done].

> **Exceptions**
>
> Facilities may book any room for maintenance.

```
quota(team) = 10 h if size <= 5
quota(team) = 20 h otherwise
```

**History**

- 2026-11: quotas introduced.
- 2026-12: Auditorium exception.

<!-- -->

- [x] Agree on quotas with facilities
- [ ] Announce the rules [IN PROGRESS]

![rooms-map.png](https://wiki.example.net/confluence/download/attachments/103/rooms-map.png?version=2&modificationDate=1765360000000&api=v2)

Contact: [facilities@example.com](mailto:facilities@example.com), or <https://rooms.example.net/help>.
