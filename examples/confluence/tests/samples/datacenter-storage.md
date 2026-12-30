## Context

Rooms were booked by e-mail. Conflicts were found late.

> **Info: Status**
>
> Accepted [ACCEPTED]

## Decision

Bookings go through the API of the API specification, as tracked by ROOM-7.

**Overlap test**

```python
def overlaps(a, b):
    return a.start < b.end and b.start < a.end
```

**Alternatives**

- A shared calendar: no quota control.
- A spreadsheet ❌.

<!-- -->

- [x] Write the decision
- [ ] Present it to the facilities team

[image: Booking flow]

Reference: [the public documentation](https://rooms.example.net/docs) and decision-record.pdf.
