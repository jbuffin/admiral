# Crew and Missions pages

The Crew and Missions pages of the new shell, their sharing and import panels, and the `crew_notes` Peek. Read before changing them.

- The Crew page is `CrewPage.tsx` (the member list by layer, the member detail at `/app/crew/<name>`, the edit form, rename sheet and notes) with `crew.ts` (the pure part: grouping, the PUT body, which input a 400 belongs beside, note scopes).
- The Missions page is `Mission{sPage,sDropped,Draft,Editor}.tsx` and `missions.ts`, on Crew's `crew-*` classes, `ListPage.tsx` and `DescribeBox.tsx`.
- Share, Import and Unpublish on both pages are `CrewShare.tsx` and `CrewImport.tsx`, which take a `ShareKind` (`CREW_FILES`, `MISSION_FILES`) for the routes and words; `MissionFacts.tsx` is a mission's card on the page and in the import preview. A kind difference goes in `ShareKind`, not in a copy of a component.
- Updates are `CrewUpdate.tsx` (the preview, diff and Apply) and `hooks/updates.ts` (the page-open check), also by `ShareKind`. Drop a name's state (`forget`) when another file may now stand at it.
- A `crew_notes` item with `scopes` is `PeekCrewPlan.tsx` in the Peek: one summary, one accept that sends each ready scope's plan revision plus only the choices made, and a disclosure per scope. It pins the Peek before accepting, so Undo outlasts the Inbox item; `CrewNotesChange.tsx` offers the same Undo on the Crew page. Without `scopes` it is the read-only `PeekCrew.tsx`. Changes arrive with the Inbox updates, with no poll. Choices and edits follow a change into a new plan by its proposals and saved lines, not its id; typed text with no such change stays on the page.
