// The server serves a ship whose turn ended as standing_by; until the shell shows it, it reads as needs_you, as it always did.
export function shellStatus<T extends { status: string }>(ship: T): T {
  return ship.status === 'standing_by' ? { ...ship, status: 'needs_you' } : ship;
}
