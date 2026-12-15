import type { ComponentChildren } from 'preact';
import type { Result } from './api';

/** Which fleet, harness and platform a 409 `risk_unaccepted` refused. */
export interface RiskRefusal {
  fleet: string;
  harness: string;
  platform: string;
}

/** The refusal a result carries, or null for any other answer. */
export const riskRefusal = (_r: Result<unknown>): RiskRefusal | null => null;

export interface RiskSheetProps {
  refusal: RiskRefusal;
  /** The fleet's name when the shell's fleet list doesn't hold it. */
  fleetName?: string;
  /** The held launch, for the first-launch lead. */
  what?: string;
  /** Set for the Inbox lead: when the held launch was refused, and the item's proposal if it has one. */
  inbox?: { at?: string; proposal?: string };
  /** The station that owns a remote fleet: the sheet is read-only. */
  stationName?: string;
  /** Runs after the risks are recorded; the sheet stays up until it settles. */
  onAccepted: () => void | Promise<void>;
  onClose: () => void;
}

/** STUB (red phase): renders nothing. */
export function RiskSheet(_p: RiskSheetProps): ComponentChildren {
  return null;
}

/** STUB (red phase): sends once and never opens the sheet. `guard` resolves to the answer after an Accept and re-send, or null when the engineer cancelled. */
export function useRiskGate(): { guard: <T>(send: () => Promise<Result<T>>, what?: string) => Promise<Result<T> | null>; sheet: ComponentChildren } {
  return { guard: (send) => send(), sheet: null };
}
