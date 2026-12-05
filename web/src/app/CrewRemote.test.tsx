// Crew has no way to another station's crew, so it must not read this station's fleet of the same key instead.
import { render, screen } from '@testing-library/preact';
import { afterEach, expect, test, vi } from 'vitest';
import type { Fleet } from './api';
import { boot, fleet, STUDIO, stopAll, stubServer } from './testRemoteFleets';

afterEach(stopAll);

test("Crew on another station's fleet is off and sends no crew request", async () => {
  const server = stubServer();
  const page = await boot('/app/crew?fleet=zulu');
  const { CrewPage } = await import('./CrewPage');
  await vi.waitFor(() => expect(page.stations.stationName(STUDIO)).toBe('Studio'));
  const remote = { ...fleet('zulu', 'Far harbor', { crew_sharing: { enabled: true, share_repo: '', sources: [] } }), station: STUDIO } as unknown as Fleet;
  render(<CrewPage fleet={remote} name="ada" title phone={false} />);
  await vi.waitFor(() => expect(screen.getByText('Only on Studio itself')).toBeTruthy());
  expect(screen.queryByRole('button', { name: 'Add crew' })).toBeNull();
  expect(server.sent.filter((r) => r.includes('/crew'))).toEqual([]);
});
