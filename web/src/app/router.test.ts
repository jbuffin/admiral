import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// router.ts reads the page's location when it loads.
const page = vi.hoisted(() => {
  const l = { pathname: '/app/inbox', search: '' };
  const install = () => {
    vi.stubGlobal('location', l);
    vi.stubGlobal('addEventListener', () => {});
    vi.stubGlobal('history', {
      replaceState: (_s: unknown, _t: string, url: string) => {
        const [pathname, search = ''] = url.split('?');
        l.pathname = pathname;
        l.search = search ? `?${search}` : '';
      },
    });
  };
  install();
  return Object.assign(l, { install });
});

import { githubPath, limitsFieldOf, limitsPath, standingOrdersPath, standingOrdersTab, routineCreating, installPath, usageAllPath, usagePath, campaignOf, campaignPath, crewOf, crewPath, missionOf, missionPath, loc, preferencesFleet, preferencesPage, startRouter, surfaceOf, chatSettingsPath, chatTerminalPath, chatTerminalOf, chatMessagePath, chatMessageOf, routineNewPath, routineOf, routinePath } from './router';
import { chatPeekOf, chatPeekPath, peekOf, peekPath, shipAddressOf, thisStation } from './shipAddress';
import { sourcesLoaded } from './shipsLink';

describe('campaign paths', () => {
  it('round-trips an id through its page path', () => {
    expect(campaignPath('3f9c0a41b7d2e8a5')).toBe('/app/campaigns/3f9c0a41b7d2e8a5');
    expect(campaignOf('/app/campaigns/3f9c0a41b7d2e8a5')).toBe('3f9c0a41b7d2e8a5');
    expect(campaignOf('/app/campaigns/3f9c0a41b7d2e8a5/')).toBe('3f9c0a41b7d2e8a5');
  });
  it('names no campaign on the list page or another surface', () => {
    expect(campaignOf('/app/campaigns')).toBeNull();
    expect(campaignOf('/app/ships')).toBeNull();
  });
  it('is the Campaigns surface, and no surface below it deeper than the id', () => {
    expect(surfaceOf('/app/campaigns/3f9c0a41b7d2e8a5')?.id).toBe('campaigns');
    expect(surfaceOf('/app/campaigns/3f9c0a41b7d2e8a5/extra')).toBeUndefined();
  });
});

describe('crew paths', () => {
  it('round-trips a member name through its page path, escaping what needs it', () => {
    expect(crewPath('ada')).toBe('/app/crew/ada');
    expect(crewOf('/app/crew/ada')).toBe('ada');
    expect(crewOf('/app/crew/ada/')).toBe('ada');
    expect(crewOf(crewPath('a b/c'))).toBe('a b/c');
  });
  it('names no member on the list page or another surface', () => {
    expect(crewOf('/app/crew')).toBeNull();
    expect(crewOf('/app/ships')).toBeNull();
    expect(crewOf('/app/crew/a/b')).toBeNull();
  });
  it('is the Crew surface, and no surface below it deeper than the name', () => {
    expect(surfaceOf('/app/crew/ada')?.id).toBe('crew');
    expect(surfaceOf('/app/crew/ada/extra')).toBeUndefined();
  });
});

describe('mission paths', () => {
  it('round-trips a mission name through its page path, which is the Missions surface', () => {
    expect(missionPath('sweep')).toBe('/app/missions/sweep');
    expect(missionOf('/app/missions/sweep/')).toBe('sweep');
    expect(missionOf(missionPath('a b/c'))).toBe('a b/c');
    expect(surfaceOf('/app/missions/sweep')?.id).toBe('missions');
  });
  it('names no mission on the list page or deeper than the name', () => {
    expect(missionOf('/app/missions')).toBeNull();
    expect(missionOf('/app/crew/ada')).toBeNull();
    expect(missionOf('/app/missions/a/b')).toBeNull();
    expect(surfaceOf('/app/missions/sweep/extra')).toBeUndefined();
  });
});

describe('standing orders paths', () => {
  it('is a tab of the Routines surface that no routine id can name', () => {
    expect(standingOrdersPath).toBe('/app/routines/standing-orders');
    expect(surfaceOf(standingOrdersPath)?.id).toBe('routines');
    expect(standingOrdersTab(standingOrdersPath)).toBe(true);
    expect(standingOrdersTab('/app/routines/standing-orders/')).toBe(true);
    expect(standingOrdersTab('/app/routines')).toBe(false);
    expect(standingOrdersTab('/app/routines/3f9c0a41b7d2e8a5')).toBe(false);
    expect(routineOf(standingOrdersPath)).toBeNull();
    expect(routineCreating(standingOrdersPath)).toBe(false);
  });
  it('puts the Limits page below a fleet in Preferences and lands on a named field by query', () => {
    expect(surfaceOf('/app/preferences/work/limits')?.id).toBe('preferences');
    expect(preferencesPage('/app/preferences/work/limits')).toBe('limits');
    expect(preferencesFleet('/app/preferences/work/limits')).toBe('work');
    expect(limitsPath('work')).toBe('/app/preferences/work/limits');
    expect(limitsPath('work', 'ceilings.t1')).toBe('/app/preferences/work/limits?field=ceilings.t1');
    expect(limitsFieldOf('?fleet=work&field=ceilings.t1')).toBe('ceilings.t1');
    expect(limitsFieldOf('?fleet=work')).toBeNull();
  });
  it('puts the GitHub page below a fleet in Preferences, beside Plugin sources', () => {
    expect(githubPath('work')).toBe('/app/preferences/work/github');
    expect(githubPath('a b')).toBe('/app/preferences/a%20b/github');
    expect(surfaceOf('/app/preferences/work/github')?.id).toBe('preferences');
    expect(preferencesPage('/app/preferences/work/github')).toBe('github');
    expect(preferencesFleet('/app/preferences/work/github')).toBe('work');
    expect(preferencesPage('/app/preferences/work/sources')).toBe('sources');
    expect(preferencesPage('/app/preferences/work/nonsense')).toBe('sources');
  });
  it('keeps limits a page of a fleet keyed admiral too, not a global page', () => {
    expect(surfaceOf('/app/preferences/admiral/limits')?.id).toBe('preferences');
    expect(preferencesFleet('/app/preferences/admiral/limits')).toBe('admiral');
  });
});

describe('routine paths', () => {
  it('round-trips an id through its page path, escaping what needs it', () => {
    expect(routinePath('9f2c')).toBe('/app/routines/9f2c');
    expect(routineOf('/app/routines/9f2c')).toBe('9f2c');
    expect(routineOf('/app/routines/9f2c/')).toBe('9f2c');
    expect(routineOf(routinePath('a b/c'))).toBe('a b/c');
    // and names none on the list, the new-routine path or another surface
    expect(routineOf('/app/routines')).toBeNull();
    expect(routineOf(routineNewPath)).toBeNull();
    expect(routineOf('/app/crew/ada')).toBeNull();
  });
  it('is the Routines surface, the new-routine path too, and nothing deeper than the id', () => {
    expect(surfaceOf('/app/routines/9f2c')?.id).toBe('routines');
    expect(surfaceOf(routineNewPath)?.id).toBe('routines');
    expect(surfaceOf('/app/routines/9f2c/extra')).toBeUndefined();
  });
});

describe('the router', () => {
  beforeEach(() => {
    page.install();
    page.search = '?fleet=zulu';
  });
  it('keeps a Campaign page path on load', () => {
    page.pathname = '/app/campaigns/3f9c0a41b7d2e8a5';
    startRouter();
    expect(page.pathname).toBe('/app/campaigns/3f9c0a41b7d2e8a5');
    expect(loc.value.path).toBe('/app/campaigns/3f9c0a41b7d2e8a5');
  });
  afterEach(() => {
    sourcesLoaded.value = false;
  });
  it('still sends an unknown path to the inbox once the sources have loaded', () => {
    sourcesLoaded.value = true;
    page.pathname = '/app/nowhere';
    startRouter();
    expect(page.pathname).toBe('/app/inbox');
  });
});

describe('the ship route', () => {
  beforeEach(() => {
    vi.resetModules();
    vi.stubGlobal('location', { pathname: '/app/ships', search: '' });
  });
  afterEach(() => {
    vi.stubGlobal('location', page);
  });

  it('is a ship under Ships, and a path with more below it is still unknown', async () => {
    const { surfaceOf } = await import('./router');
    expect(surfaceOf('/app/ships/s-abc')?.id).toBe('ships');
    expect(shipAddressOf('/app/ships/s-abc')).toEqual({ session: 's-abc' });
    expect(shipAddressOf('/app/ships')).toBeNull();
    expect(shipAddressOf('/app/inbox')).toBeNull();
    expect(surfaceOf('/app/ships/s-abc/more')).toBeUndefined();
  });

  it('knows the Orders screen at /app/orders', async () => {
    const { surfaceOf, surfacePath } = await import('./router');
    expect(surfaceOf('/app/orders')?.id).toBe('orders');
    expect(surfacePath(surfaceOf('/app/orders')!)).toBe('/app/orders');
  });

  it('survives a reload and keeps ?fleet=', async () => {
    vi.stubGlobal('location', { pathname: '/app/ships/s-abc', search: '?fleet=alpha' });
    const replaceState = vi.fn();
    vi.stubGlobal('history', { replaceState, pushState: vi.fn() });
    vi.stubGlobal('addEventListener', vi.fn());
    const { startRouter, loc } = await import('./router');
    startRouter();
    expect(replaceState).not.toHaveBeenCalled();
    expect(loc.value).toEqual({ path: '/app/ships/s-abc', search: '?fleet=alpha' });
  });
});

describe('Remote access route', () => {
  it('is its own Preferences surface under the reserved admiral segment, and a fleet named remote or admiral keeps its pages', () => {
    expect(surfaceOf('/app/preferences/admiral/remote')?.id).toBe('preferences');
    expect(preferencesFleet('/app/preferences/admiral/remote')).toBeNull();
    expect(preferencesPage('/app/preferences/admiral/remote')).toBe('remote');

    expect(preferencesFleet('/app/preferences/remote/fleet')).toBe('remote');
    expect(preferencesPage('/app/preferences/remote/fleet')).toBe('fleet');
    expect(preferencesFleet('/app/preferences/admiral/sources')).toBe('admiral');
    expect(preferencesPage('/app/preferences/admiral/sources')).toBe('sources');
    expect(surfaceOf('/app/preferences/admiral/bogus')).toBeUndefined();
    expect(surfaceOf('/app/preferences/zulu/remote')).toBeUndefined();
  });
});

describe('Install app route', () => {
  it('lives under the reserved admiral segment, and install under any other key is no page', () => {
    expect(installPath).toBe('/app/preferences/admiral/install');
    expect(surfaceOf(installPath)?.id).toBe('preferences');
    expect(preferencesFleet(installPath)).toBeNull();
    expect(preferencesPage(installPath)).toBe('install');
    expect(surfaceOf('/app/preferences/zulu/install')).toBeUndefined();
  });
});

describe('Usage routes', () => {
  it('has a page under each fleet and a cross-fleet page under the reserved admiral segment', () => {
    expect(usagePath('zulu')).toBe('/app/preferences/zulu/usage');
    expect(usageAllPath).toBe('/app/preferences/admiral/all-usage');
    expect(surfaceOf('/app/preferences/zulu/usage')?.id).toBe('preferences');
    expect(preferencesFleet('/app/preferences/zulu/usage')).toBe('zulu');
    expect(preferencesPage('/app/preferences/zulu/usage')).toBe('usage');
    expect(surfaceOf(usageAllPath)?.id).toBe('preferences');
    expect(preferencesFleet(usageAllPath)).toBeNull();
    expect(preferencesPage(usageAllPath)).toBe('all-usage');
  });

  it('leaves admiral/usage to a fleet keyed admiral', () => {
    expect(usagePath('admiral')).not.toBe(usageAllPath);
    expect(surfaceOf(usagePath('admiral'))?.id).toBe('preferences');
    expect(preferencesFleet(usagePath('admiral'))).toBe('admiral');
    expect(preferencesPage(usagePath('admiral'))).toBe('usage');
    expect(surfaceOf('/app/preferences/zulu/all-usage')).toBeUndefined();
  });
});

describe('the Peek route', () => {
  it('names a ship stop, a crew boat stop and a file item, each a path under the Inbox', () => {
    expect(peekPath({ session: 's-abc' })).toBe('/app/inbox/s-abc');
    expect(peekPath({ session: 's-abc', crew: 'scout' })).toBe('/app/inbox/s-abc/crew/scout');
    expect(peekPath({ session: 's-abc', item: 'q-port' })).toBe('/app/inbox/s-abc/item/q-port');
    for (const p of ['/app/inbox/s-abc', '/app/inbox/s-abc/crew/scout', '/app/inbox/s-abc/item/q-port']) expect(surfaceOf(p)?.id).toBe('inbox');
    expect(peekOf('/app/inbox/s-abc')).toEqual({ session: 's-abc' });
    expect(peekOf('/app/inbox/s-abc/crew/scout')).toEqual({ session: 's-abc', crew: 'scout' });
    expect(peekOf('/app/inbox/s-abc/item/q-port')).toEqual({ session: 's-abc', item: 'q-port' });
    expect(peekPath({ session: 's-abc', merge: true })).toBe('/app/inbox/s-abc/merge');
    expect(peekOf('/app/inbox/s-abc/merge')).toEqual({ session: 's-abc', merge: true });
    expect(peekPath({ session: 's-abc', rereview: true })).toBe('/app/inbox/s-abc/rereview');
    expect(peekOf('/app/inbox/s-abc/rereview')).toEqual({ session: 's-abc', rereview: true });
    expect(peekOf('/app/inbox/s-abc/rereview/x')).toBeNull();
    expect(peekOf('/app/inbox/s-abc/item/q-port/')).toEqual({ session: 's-abc', item: 'q-port' });
  });

  it('round-trips segments that need escaping', () => {
    const target = { session: 'a b', item: 'q 1/2' };
    expect(peekPath(target)).toBe('/app/inbox/a%20b/item/q%201%2F2');
    expect(peekOf(peekPath(target))).toEqual(target);
  });

  it('names no Peek on the list, another surface or a path it does not know', () => {
    expect(peekOf('/app/inbox')).toBeNull();
    expect(peekOf('/app/ships/s-abc')).toBeNull();
    expect(peekOf('/app/inbox/s-abc/%E0%A4%A')).toBeNull();
    for (const p of ['/app/inbox/s-abc/crew', '/app/inbox/s-abc/item', '/app/inbox/s-abc/other/x', '/app/inbox/s-abc/item/q/extra', '/app/inbox/s-abc/crew/scout/extra']) {
      expect(peekOf(p), p).toBeNull();
      expect(surfaceOf(p), p).toBeUndefined();
    }
  });

  it('names no Peek for a session or crew name holding a slash, which would share a queue key with another path', () => {
    expect(peekOf('/app/inbox/a%2Fb')).toBeNull();
    expect(peekOf('/app/inbox/a%2Fb/crew/c')).toBeNull();
    expect(peekOf('/app/inbox/a/crew/b%2Fc')).toBeNull();
  });

  it('survives a reload on a Peek path, and an unknown path under the Inbox lands on the list', async () => {
    vi.resetModules();
    const open = async (pathname: string) => {
      vi.stubGlobal('location', { pathname, search: '?fleet=alpha' });
      const replaceState = vi.fn();
      vi.stubGlobal('history', { replaceState, pushState: vi.fn() });
      vi.stubGlobal('addEventListener', vi.fn());
      const { startRouter } = await import('./router');
      startRouter();
      return replaceState;
    };
    expect(await open('/app/inbox/s-abc/item/q-port')).not.toHaveBeenCalled();
    vi.resetModules();
    expect(await open('/app/inbox/s-abc/nowhere/x')).toHaveBeenCalledWith(null, '', '/app/inbox?fleet=alpha');
    vi.stubGlobal('location', page);
  });
});

describe("a fleet's AdmiralBot page", () => {
  it('has its own path below the fleet and names that page', () => {
    expect(chatSettingsPath('harbor')).toBe('/app/preferences/harbor/admiralbot');
    expect(preferencesFleet('/app/preferences/harbor/admiralbot')).toBe('harbor');
    expect(preferencesPage('/app/preferences/harbor/admiralbot')).toBe('admiralbot');
  });
  it('is part of Preferences', () => {
    expect(surfaceOf('/app/preferences/harbor/admiralbot')?.id).toBe('preferences');
  });
});

describe('chat message paths', () => {
  it('names a fleet and a message, and belongs to the Chat surface', () => {
    expect(chatMessagePath('work', 'm-7')).toBe('/app/chat/work/message/m-7');
    expect(chatMessageOf('/app/chat/work/message/m-7')).toEqual({ fleet: 'work', message: 'm-7' });
    expect(surfaceOf('/app/chat/work/message/m-7')?.id).toBe('chat');
    expect(chatPeekOf('/app/chat/work/message/m-7')).toBeNull();
    expect(chatTerminalOf('/app/chat/work/message/m-7')).toBeNull();
  });

  it('round-trips a fleet key and a message id that need encoding', () => {
    for (const [fleet, message] of [['a/b', 'x y#1'], ['message', 'terminal'], ['100%', '?q=1']]) {
      expect(chatMessageOf(chatMessagePath(fleet, message))).toEqual({ fleet, message });
    }
  });

  it('is not a path when the message is missing or the path has more', () => {
    expect(chatMessageOf('/app/chat/work/message')).toBeNull();
    expect(chatMessageOf('/app/chat/work/message/m-7/more')).toBeNull();
    expect(surfaceOf('/app/chat/work/message/m-7/more')).toBeUndefined();
  });
});

describe('chat terminal paths', () => {
  it('round-trips a fleet key through its terminal path, which belongs to the Chat surface', () => {
    expect(chatTerminalPath('harbor')).toBe('/app/chat/harbor/terminal');
    expect(chatTerminalOf('/app/chat/harbor/terminal')).toBe('harbor');
    expect(surfaceOf('/app/chat/harbor/terminal')?.id).toBe('chat');
    expect(chatPeekOf('/app/chat/harbor/terminal')).toBeNull();
  });

  it('encodes a fleet key so a slash or a space survives, and a key named terminal or item stays itself', () => {
    for (const key of ['a/b', 'my fleet', 'terminal', 'item', '100%']) {
      expect(chatTerminalOf(chatTerminalPath(key))).toBe(key);
    }
  });

  it('names no terminal for other paths', () => {
    for (const path of ['/app/chat', '/app/chat/harbor', '/app/chat/harbor/terminal/x', '/app/chat//terminal', '/app/inbox/harbor/terminal', '/app/chat/%E0%A4%A/terminal']) {
      expect(chatTerminalOf(path)).toBeNull();
    }
    expect(surfaceOf('/app/chat/harbor/terminal/x')).toBeUndefined();
  });
});

describe('Notifications route', () => {
  it('is a global page under the reserved admiral segment, and a fleet named admiral has no such page', () => {
    expect(surfaceOf('/app/preferences/admiral/notifications')?.id).toBe('preferences');
    expect(preferencesFleet('/app/preferences/admiral/notifications')).toBeNull();
    expect(preferencesPage('/app/preferences/admiral/notifications')).toBe('notifications');
    expect(surfaceOf('/app/preferences/zulu/notifications')).toBeUndefined();
  });
});

describe('the Chat Peek route', () => {
  it('belongs to Chat', () => {
    expect(surfaceOf('/app/chat/harbor/item/s-abc/q-1')?.id).toBe('chat');
  });
});

describe('another station’s routes', () => {
  afterEach(() => {
    thisStation.value = '';
  });

  it.each([
    ['/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/ships/s-abc', 'ships'],
    ['/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc', 'inbox'],
    ['/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/inbox/s-abc/item/q-1', 'inbox'],
    ['/app/stations/b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2/chat/harbor/item/s-abc/q-1', 'chat'],
  ])('keeps %s on load, under its surface', (path, surface) => {
    thisStation.value = 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1';
    page.install();
    page.pathname = path;
    page.search = '';
    sourcesLoaded.value = true;
    startRouter();
    sourcesLoaded.value = false;
    expect(page.pathname).toBe(path);
    expect(surfaceOf(path)?.id).toBe(surface);
  });
});

describe('Stations route', () => {
  it('is a global Preferences page under the reserved admiral segment, and a fleet named stations keeps its pages', () => {
    expect(preferencesPage('/app/preferences/admiral/stations')).toBe('stations');
    expect(preferencesFleet('/app/preferences/admiral/stations')).toBeNull();
    expect(surfaceOf('/app/preferences/admiral/stations')?.id).toBe('preferences');

    expect(preferencesFleet('/app/preferences/stations/fleet')).toBe('stations');
    expect(preferencesPage('/app/preferences/stations/fleet')).toBe('fleet');
    expect(surfaceOf('/app/preferences/zulu/stations')).toBeUndefined();
  });
});

describe("a chat path for another station's fleet", () => {
  const ref = 'fedcba9876543210fedcba9876543210:harbor';
  const ship = 'b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2';

  it('round-trips the ref through the message and terminal paths', () => {
    expect(chatMessageOf(chatMessagePath(ref, 'm-7'))).toEqual({ fleet: ref, message: 'm-7' });
    expect(chatTerminalOf(chatTerminalPath(ref))).toBe(ref);
  });

  it("keeps the ship's station in front and puts the ref in the fleet segment of a Peek path", () => {
    const path = chatPeekPath(ref, { station: ship, session: 's-abc' }, 'q-1');
    expect(path).toBe(`/app/stations/${ship}/chat/${encodeURIComponent(ref)}/item/s-abc/q-1`);
    expect(chatPeekOf(path)).toEqual({ station: ship, fleet: ref, session: 's-abc', item: 'q-1' });
  });

  it("spells a local fleet's chat paths with its bare key", () => {
    expect(chatTerminalPath('work')).toBe('/app/chat/work/terminal');
    expect(chatMessagePath('work', 'm-7')).toBe('/app/chat/work/message/m-7');
    expect(chatPeekPath('work', { session: 's-abc' }, 'q-1')).toBe('/app/chat/work/item/s-abc/q-1');
  });
});
