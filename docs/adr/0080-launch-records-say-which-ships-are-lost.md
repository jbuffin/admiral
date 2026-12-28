# 80. Launch records say which ships are lost

Status: accepted

## Context

[ADR 0037](0037-a-lost-ship-is-recorded-and-resumable.md) decided that a ship whose session disappears stays listed as lost. That needs something on disk to compare tmux with, and a rule that never calls a ship lost when Admiral merely can't see it.

## Decision

- **A launch record** is one private file per ship, named after its session, in `$ADMIRAL_HOME/launched/`, written from the launch request and what started, not from session options the ship can rewrite. While the ship runs, its title, link, carried PRs and which of them it reviews follow the session, so a Resume has them. A running ship seen without one, at startup or later, gets a record from its options that names what it could not know.
- **Lost needs positive evidence.** The ship's server has been read and is running or definitely gone (a socket whose probe was unclear counts as not read), the session is neither listed nor unreadable, Admiral is not launching, waking, handing over or ending the ship, and `tmux has-session` on the record's socket answers no. Anything less waits for a later pass.
- **A lost ship keeps its name, order and place** until it is resumed or dismissed. It counts toward no cap and holds no resources.
- **Resume is the same launch again**, from the record, on the recorded conversation. It is not a new ship: no second `launched`, no new round, and no cap, since the ship already counted.
- **A Resume has not happened until a hook says so.** A harness that exits first leaves the ship lost, offering only a fresh start, so a bad conversation is not resumed again and again.
- **Restricted, event and promoted ships are not resumed.** A relaunch cannot rebuild the fence they ran behind.

## Consequences

- Supersedes [ADR 0012](0012-ships-live-in-tmux-and-the-rest-in-admiral-home.md)'s rule that an order shows again once its ship is lost with tmux.
- A ship whose pane had already ended when its session went just goes, as before.
- A record's title, link, crew boats and, later, conversation id come from tmux options the ship can write. Only the id, from `@admiral-conversation`, is checked by the server before it is taken.

## Amendment: a Windows station

Where this record says tmux, a Windows station has its session host ([ADR 0062](0062-windows-ships-run-in-admirals-own-conpty-host.md)), and `tmux has-session` is the host answering whether it has the session.

- The evidence is narrower there. Only a dial that finds no host, or a host that has been read and says it has no such session, makes a ship lost. A busy pipe, a timeout, a pipe held by another program, a dropped connection and a host too old to read all mean it cannot be told.
- One host holds every ship, so a host that stops loses them all, whether the server was up, was down, or found a new empty host in its place.
