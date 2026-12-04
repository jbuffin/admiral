export interface OrderedStation {
  id: string;
  name: string;
  /** Why it can't be chosen; empty when it can. */
  why: string;
}

/** The picker's cards in the order they show; `home` is this station's id until another is the home station. */
export function orderStations<T extends OrderedStation>(self: T, others: T[], recent: string[], home: string = self.id): T[] {
  void recent;
  void home;
  return [self, ...[...others].sort((a, b) => Number(!!a.why) - Number(!!b.why) || a.name.localeCompare(b.name))];
}
