export interface OrderedStation {
  id: string;
  name: string;
  /** Why it can't be chosen; empty when it can. */
  why: string;
}

/** The picker's cards in the order they show; `home` is this station's id until another is the home station. */
export function orderStations<T extends OrderedStation>(self: T, others: T[], recent: string[], home: string = self.id): T[] {
  const all = [self, ...others];
  const first = all.find((s) => s.id === home) ?? self;
  const rest = all.filter((s) => s !== first).sort((a, b) => Number(!!a.why) - Number(!!b.why) || a.name.localeCompare(b.name));
  const latest = recent.flatMap((id) => rest.filter((s) => s.id === id && !s.why)).slice(0, 2);
  return [first, ...latest, ...rest.filter((s) => !latest.includes(s))];
}
