import { afterEach, describe, expect, it } from 'vitest';
import { thisStation } from './shipAddress';
import { SELF, STUDIO } from './testStations';
import type { MooredPR, Order, OrderView, Ship, Source } from './api';
import type { RowAction } from './moored';
import { stackBarLine } from './prTab';
import { selectedRow, withSelectedOrder } from './orderDetail';
import { parseExpanded } from './expandedParents';
import { boxState, chainGroupCanStack, chainGroupLine, checkedUrls, defaultTab, defaultTarget, filterRows, forYou, groupRowActions, headerTime, isIssueTab, issuesLabel, keepChecked, launchRef, newCampaignRefs, newCampaignSearch, openTab, orderRef, parentNote, refreshedLine, refreshTarget, repoName, repoOptions, selectableRows, selectAfterChoose, selection, stackGroupLine, stackLaunchLines, tabs, viewGroups, viewRows, withoutParentNote } from './ordersView';
import type { OrderRow, SelectState } from './ordersView';

const NOW = Date.parse('2026-11-14T12:00:00Z');
const ago = (ms: number) => new Date(NOW - ms).toISOString();
const H = 3600_000;
const D = 24 * H;

const pr = (over: Partial<NonNullable<Order['pr']>> = {}): NonNullable<Order['pr']> => ({
  state: 'OPEN',
  review: 'REVIEW_REQUIRED',
  checks: 'SUCCESS',
  mergeable: 'MERGEABLE',
  conflicts: false,
  ...over,
});
const order = (id: string, over: Partial<Order> = {}): Order => ({
  id,
  title: `Title of ${id}`,
  url: `https://github.com/acme/api/pull/${id.replace(/\D/g, '')}`,
  repo: 'acme/api',
  ...over,
});
const view = (id: string, title: string, orders: Order[], over: Partial<OrderView> = {}): OrderView => ({ id, title, orders, ...over });
const source = (key: string, name: string, plugin: string, views: OrderView[], over: Partial<Source>): Source => ({
  key,
  name,
  plugin,
  fleet: 'zulu',
  icon_url: '',
  has_schema: false,
  state: 'running',
  error: null,
  warnings: [],
  views,
  ...over,
});
const gh = (views: OrderView[], over: Partial<Source> = {}): Source => source('gh', 'GitHub', 'github', views, { capabilities: ['refresh'], ...over });
const plugin = (key: string, name: string, views: OrderView[], over: Partial<Source> = {}): Source => source(key, name, 'test', views, { capabilities: [], ...over });

const ids = (rows: { order: Order }[]) => rows.map((r) => r.order.id);

describe('For you groups', () => {
  const reviewPR = (id: string, over: Partial<Order> = {}) => order(id, { pr: pr(), author: 'alice', review_requested_at: ago(2 * H), reviewed_since_push: false, ...over });
  const asGroups = (views: OrderView[]) => forYou([gh(views)], NOW);

  it('puts a review-requested PR you have not reviewed since the last push in Needs you', () => {
    const g = asGroups([view('review-requested', 'Review requested', [reviewPR('acme/api#1')])]);
    expect(ids(g.needsYou)).toEqual(['acme/api#1']);
    expect(g.waiting).toEqual([]);
  });

  it("leaves it out of Needs you when only another station's own ship asks again", () => {
    thisStation.value = SELF;
    const o = reviewPR('acme/api#1', { reviewed_since_push: true });
    const theirs = { session: 's1', name: 'theirs', station: STUDIO, status: 'moored', launched: '', url: o.url, prs: [{ url: o.url, state: 'OPEN', reviewing: true, responded: true }] } as unknown as Ship;
    try {
      expect(forYou([gh([view('review-requested', 'Review requested', [o])])], NOW, [theirs]).needsYou).toEqual([]);
    } finally {
      thisStation.value = '';
    }
  });

  it('puts it in Waiting on others once you reviewed since the push', () => {
    const g = asGroups([view('review-requested', 'Review requested', [reviewPR('acme/api#1', { reviewed_since_push: true })])]);
    expect(g.needsYou).toEqual([]);
    expect(ids(g.waiting)).toEqual(['acme/api#1']);
  });

  it('treats a review-requested PR whose reviewed_since_push is missing as not reviewed', () => {
    const o = reviewPR('acme/api#1');
    delete o.reviewed_since_push;
    expect(ids(asGroups([view('review-requested', 'Review requested', [o])]).needsYou)).toEqual(['acme/api#1']);
  });

  it.each([
    ['changes requested', { review: 'CHANGES_REQUESTED' }],
    ['a failing check count', { failing_check_count: 1 }],
    ['checks FAILURE', { checks: 'FAILURE' }],
    ['checks ERROR', { checks: 'ERROR' }],
    ['conflicts', { conflicts: true }],
    ['mergeable CONFLICTING', { mergeable: 'CONFLICTING' }],
  ])('puts your open PR with %s in Needs you', (_name, over) => {
    const g = asGroups([view('my-prs', 'My PRs', [order('acme/api#2', { pr: pr(over) })])]);
    expect(ids(g.needsYou)).toEqual(['acme/api#2']);
    expect(g.waiting).toEqual([]);
  });

  it('puts your approved, green PR in Waiting on others', () => {
    const g = asGroups([view('my-prs', 'My PRs', [order('acme/api#2', { pr: pr({ review: 'APPROVED', ready: true }) })])]);
    expect(g.needsYou).toEqual([]);
    expect(ids(g.waiting)).toEqual(['acme/api#2']);
  });

  it('does not put your closed PR with a failing check in Needs you', () => {
    const g = asGroups([view('my-prs', 'My PRs', [order('acme/api#2', { pr: pr({ state: 'MERGED', checks: 'FAILURE' }) })])]);
    expect(g.needsYou).toEqual([]);
  });

  it('puts a hot assigned issue in Needs you and a cold one in Waiting on others', () => {
    const g = asGroups([
      view('assigned-to-me', 'Assigned to me', [
        order('acme/api#3', { url: 'https://github.com/acme/api/issues/3', hot: true }),
        order('acme/api#4', { url: 'https://github.com/acme/api/issues/4', hot: false }),
      ]),
    ]);
    expect(ids(g.needsYou)).toEqual(['acme/api#3']);
    expect(ids(g.waiting)).toEqual(['acme/api#4']);
  });

  it('does not count an assigned PR, hot or not, as a hot issue', () => {
    const g = asGroups([view('assigned-to-me', 'Assigned to me', [order('acme/api#5', { pr: pr(), hot: true })])]);
    expect(g.needsYou).toEqual([]);
    expect(ids(g.waiting)).toEqual(['acme/api#5']);
  });

  it('shows an order in both my-prs and review-requested once, in Needs you when either rule holds', () => {
    const mine = order('acme/api#6', { pr: pr({ review: 'APPROVED' }) });
    const asked = reviewPR('acme/api#6', { url: mine.url });
    const g = asGroups([view('review-requested', 'Review requested', [asked]), view('my-prs', 'My PRs', [mine])]);
    expect(ids(g.needsYou)).toEqual(['acme/api#6']);
    expect(g.waiting).toEqual([]);
    expect(g.count).toBe(1);
  });

  it('matches orders without a url by source and id', () => {
    const a = order('acme/api#7', { url: undefined, pr: pr() });
    const g = asGroups([view('my-prs', 'My PRs', [a]), view('assigned-to-me', 'Assigned to me', [{ ...a }])]);
    expect(g.count).toBe(1);
  });

  it('counts only the three default views of the GitHub source', () => {
    const g = forYou(
      [
        gh([view('my-prs', 'My PRs', [order('acme/api#8', { pr: pr() })]), view('stale', 'Stale', [order('acme/api#9', { pr: pr() })])]),
        plugin('lin', 'Linear', [view('my-prs', 'My PRs', [order('LIN-1', { hot: true })]), view('assigned-to-me', 'Assigned', [order('LIN-2', { hot: true })])]),
      ],
      NOW,
    );
    expect(ids(g.waiting)).toEqual(['acme/api#8']);
    expect(g.needsYou).toEqual([]);
    expect(g.count).toBe(1);
  });

  it('counts the Needs you group and every yours order', () => {
    const g = asGroups([
      view('review-requested', 'Review requested', [reviewPR('acme/api#1'), reviewPR('acme/api#10', { reviewed_since_push: true })]),
      view('my-prs', 'My PRs', [order('acme/api#2', { pr: pr({ review: 'CHANGES_REQUESTED' }) })]),
    ]);
    expect(g.needsYou).toHaveLength(2);
    expect(g.waiting).toHaveLength(1);
    expect(g.count).toBe(3);
  });

  it('is empty with no GitHub source', () => {
    expect(forYou([plugin('lin', 'Linear', [view('v', 'V', [order('LIN-1')])])], NOW)).toEqual({ needsYou: [], waiting: [], count: 0 });
    expect(forYou([], NOW).count).toBe(0);
  });
});

describe('the reason line', () => {
  const only = (viewId: string, o: Order) => {
    const g = forYou([gh([view(viewId, viewId, [o])])], NOW);
    return [...g.needsYou, ...g.waiting][0];
  };

  it('says when a review was requested and by whom opened', () => {
    const row = only('review-requested', order('acme/api#1', { pr: pr(), author: 'alice', review_requested_at: ago(2 * H) }));
    expect(row.reason).toBe('review requested 2h ago · @alice');
  });

  it('drops the part whose field is missing', () => {
    expect(only('review-requested', order('acme/api#1', { pr: pr(), review_requested_at: ago(2 * H) })).reason).toBe('review requested 2h ago');
    expect(only('review-requested', order('acme/api#1', { pr: pr(), author: 'alice' })).reason).toBe('review requested · @alice');
  });

  it.each([
    ['one failing check', { failing_check_count: 1 }, 'your PR · 1 check failing'],
    ['two failing checks', { failing_check_count: 2 }, 'your PR · 2 checks failing'],
    ['a failing rollup with no count', { checks: 'FAILURE' }, 'your PR · checks failing'],
    ['changes requested', { review: 'CHANGES_REQUESTED' }, 'your PR · changes requested'],
    ['conflicts', { conflicts: true }, 'your PR · conflicts'],
  ])('says why your PR needs you: %s', (_n, over, line) => {
    expect(only('my-prs', order('acme/api#2', { pr: pr(over) })).reason).toBe(line);
  });

  it('starts a waiting PR of yours with "your PR"', () => {
    expect(only('my-prs', order('acme/api#2', { pr: pr({ review: 'APPROVED', ready: true }) })).reason).toMatch(/^your PR/);
  });

  it('says "assigned" for an assigned issue, hot or not', () => {
    expect(only('assigned-to-me', order('acme/api#3', { hot: true })).reason).toBe('assigned');
    expect(only('assigned-to-me', order('acme/api#3')).reason).toBe('assigned');
  });

  it('reads a GitHub row in a view tab as opened time and author', () => {
    const src = gh([view('v1', 'Everything', [order('acme/api#1', { opened_at: ago(3 * D), author: 'carol' }), order('acme/api#2', { opened_at: ago(3 * D) }), order('acme/api#3', { author: 'carol' })])]);
    const rows = viewRows([src], 'gh/v1', NOW);
    expect(rows.map((r) => r.reason)).toEqual(['opened 3d ago · @carol', 'opened 3d ago', '@carol']);
  });

  it('reads a plugin row with a repo as its id and view name', () => {
    const src = plugin('lin', 'Linear', [view('triage', 'Triage', [order('LIN-12', { url: undefined, repo: 'acme/api' })])]);
    expect(viewRows([src], 'lin/triage', NOW)[0].reason).toBe('LIN-12 · Triage');
  });

  it('reads a plugin row with no repo as the view name alone, since its ref already shows the id', () => {
    const src = plugin('lin', 'Linear', [view('triage', 'Triage', [order('LIN-12', { url: undefined, repo: undefined })])]);
    expect(viewRows([src], 'lin/triage', NOW)[0].reason).toBe('Triage');
  });
});

describe('the state word', () => {
  const forYouRow = (viewId: string, o: Order) => {
    const g = forYou([gh([view(viewId, viewId, [o])])], NOW);
    return [...g.needsYou, ...g.waiting][0];
  };

  it.each([
    ['Ready to merge', 'my-prs', { pr: pr({ ready: true, review: 'APPROVED' }) }],
    ['Changes requested', 'my-prs', { pr: pr({ review: 'CHANGES_REQUESTED' }) }],
    ['Checks failing', 'my-prs', { pr: pr({ failing_check_count: 1 }) }],
    ['Conflicts', 'my-prs', { pr: pr({ conflicts: true }) }],
    ['Review requested', 'review-requested', { pr: pr(), reviewed_since_push: false }],
    ['High', 'assigned-to-me', { hot: true }],
    ['', 'assigned-to-me', {}],
    ['', 'my-prs', { pr: pr({ review: 'APPROVED' }) }],
    ['', 'review-requested', { pr: pr(), reviewed_since_push: true }],
  ] as [string, string, Partial<Order>][])('reads %j for the order in %s', (word, viewId, over) => {
    expect(forYouRow(viewId, order('acme/api#1', over)).state).toBe(word);
  });

  it('takes the first that applies: ready, changes, checks, conflicts, review requested, high', () => {
    const state = (over: Partial<NonNullable<Order['pr']>>, extra: Partial<Order> = {}) => forYouRow('review-requested', order('acme/api#1', { pr: pr(over), reviewed_since_push: false, ...extra })).state;
    expect(state({ ready: true, review: 'CHANGES_REQUESTED', checks: 'FAILURE', conflicts: true })).toBe('Ready to merge');
    expect(state({ review: 'CHANGES_REQUESTED', checks: 'FAILURE', conflicts: true })).toBe('Changes requested');
    expect(state({ checks: 'FAILURE', conflicts: true })).toBe('Checks failing');
    expect(state({ conflicts: true })).toBe('Conflicts');
    expect(state({}, { hot: true })).toBe('Review requested');
  });

  it('colors the word only for a row in Needs you', () => {
    const g = forYou(
      [gh([view('my-prs', 'My PRs', [order('acme/api#1', { pr: pr({ review: 'CHANGES_REQUESTED' }) }), order('acme/api#2', { pr: pr({ ready: true, review: 'APPROVED' }) })])])],
      NOW,
    );
    expect(g.needsYou.map((r) => [r.state, r.needsYou])).toEqual([['Changes requested', true]]);
    expect(g.waiting.map((r) => [r.state, r.needsYou])).toEqual([['Ready to merge', false]]);
  });

  it('gives a view-tab row the same word, colored when the order is in Needs you', () => {
    const src = gh([view('review-requested', 'Review requested', [order('acme/api#1', { pr: pr(), reviewed_since_push: false }), order('acme/api#2', { pr: pr(), reviewed_since_push: true })])]);
    expect(viewRows([src], 'gh/review-requested', NOW).map((r) => [r.state, r.needsYou])).toEqual([
      ['Review requested', true],
      ['', false],
    ]);
  });
});

describe('the reference', () => {
  it('reads owner/repo #number from the repo and the id', () => {
    expect(orderRef(order('acme/api#7'))).toBe('acme/api #7');
  });

  it('falls back to the url when the order has no repo', () => {
    const url = 'https://github.com/acme/api/pull/7';
    expect(orderRef(order('acme/api#7', { repo: undefined, url }))).toBe('acme/api #7');
  });
});

describe('tabs', () => {
  const lin = plugin('lin', 'Linear', [view('triage', 'Triage', [order('LIN-1')]), view('mine', 'Mine', [order('LIN-2'), order('LIN-3')])]);
  const ghSrc = gh([view('assigned-to-me', 'Assigned to me', [order('acme/api#1')]), view('my-prs', 'My PRs', [order('acme/api#2', { pr: pr() })]), view('custom', 'Custom', [])]);

  it('puts For you first with its count of distinct yours orders', () => {
    const t = tabs([ghSrc]);
    expect(t[0].title).toBe('For you');
    expect(t[0].count).toBe(2);
  });

  it('lists GitHub views, then plugin views, each source in its own view order, whatever the order of sources', () => {
    expect(tabs([lin, ghSrc]).map((t) => t.title)).toEqual(['For you', 'Assigned to me', 'My PRs', 'Custom', 'Linear: Triage', 'Linear: Mine']);
  });

  it('keeps plugin sources in the order given', () => {
    const jira = plugin('jira', 'Jira', [view('open', 'Open', [])]);
    expect(tabs([ghSrc, jira, lin]).map((t) => t.title).slice(4)).toEqual(['Jira: Open', 'Linear: Triage', 'Linear: Mine']);
  });

  it('prefixes a plugin view with its source name only once the fleet has two sources', () => {
    expect(tabs([lin]).map((t) => t.title)).toEqual(['For you', 'Triage', 'Mine']);
    expect(tabs([ghSrc, lin]).map((t) => t.title)).toContain('Linear: Triage');
    expect(tabs([ghSrc, lin]).map((t) => t.title)).toContain('Assigned to me');
  });

  it('counts each view\'s orders', () => {
    const t = tabs([ghSrc, lin]);
    const count = (title: string) => t.find((x) => x.title === title)?.count;
    expect(count('Assigned to me')).toBe(1);
    expect(count('Custom')).toBe(0);
    expect(count('Linear: Mine')).toBe(2);
  });

  it('counts an order that repeats a url once', () => {
    const dup = gh([view('v', 'V', [order('acme/api#1'), order('acme/api#1-again', { url: order('acme/api#1').url }), order('acme/api#2')])]);
    expect(tabs([dup]).find((t) => t.title === 'V')?.count).toBe(2);
    expect(viewRows([dup], 'gh/v', NOW)).toHaveLength(2);
  });

  it('counts orders without a url once per source and id', () => {
    const dup = plugin('lin', 'Linear', [view('v', 'V', [order('LIN-1', { url: undefined }), order('LIN-1', { url: undefined }), order('LIN-2', { url: undefined })])]);
    expect(tabs([dup]).find((t) => t.title === 'V')?.count).toBe(2);
  });

  describe('as the GitHub settings page arranged them', () => {
    const withTabs = (t: { id: string; title: string }[]) => ({ ...ghSrc, tabs: t });
    const titles = (srcs: Source[]) => tabs(srcs).map((x) => x.title);

    it('puts For you where the list puts it', () => {
      const src = withTabs([{ id: 'assigned-to-me', title: 'Assigned to me' }, { id: 'for-you', title: 'For you' }, { id: 'my-prs', title: 'My PRs' }, { id: 'custom', title: 'Custom' }]);
      expect(titles([src])).toEqual(['Assigned to me', 'For you', 'My PRs', 'Custom']);
      expect(tabs([src])[1].count).toBe(2);
    });

    it('keeps the For you tab id when it is renamed', () => {
      const src = withTabs([{ id: 'for-you', title: 'Inbox' }, { id: 'assigned-to-me', title: 'Assigned to me' }, { id: 'my-prs', title: 'My PRs' }, { id: 'custom', title: 'Custom' }]);
      expect(titles([src])[0]).toBe('Inbox');
      expect(tabs([src])[0].id).toBe(tabs([ghSrc])[0].id);
    });

    it('drops For you when it is hidden', () => {
      const src = withTabs([{ id: 'assigned-to-me', title: 'Assigned to me' }, { id: 'my-prs', title: 'My PRs' }, { id: 'custom', title: 'Custom' }]);
      expect(titles([src])).toEqual(['Assigned to me', 'My PRs', 'Custom']);
    });

    it('drops a hidden search view, and shows a renamed one under its new title', () => {
      const src = withTabs([{ id: 'for-you', title: 'For you' }, { id: 'assigned-to-me', title: 'My plate' }, { id: 'custom', title: 'Custom' }]);
      expect(titles([src])).toEqual(['For you', 'My plate', 'Custom']);
      expect(tabs([src]).find((x) => x.title === 'My plate')?.count).toBe(1);
    });

    it('still puts plugin views after the GitHub ones', () => {
      const src = withTabs([{ id: 'my-prs', title: 'My PRs' }, { id: 'for-you', title: 'For you' }]);
      expect(titles([lin, src])).toEqual(['My PRs', 'For you', 'Linear: Triage', 'Linear: Mine']);
    });

    it('reads a source with no tabs list as every view, For you first', () => {
      expect(titles([ghSrc])).toEqual(['For you', 'Assigned to me', 'My PRs', 'Custom']);
    });

    it('still counts For you from the default views when it is hidden', () => {
      const src = withTabs([{ id: 'assigned-to-me', title: 'Assigned to me' }]);
      expect(forYou([src], NOW).count).toBe(forYou([ghSrc], NOW).count);
      expect(forYou([src], NOW).count).toBe(2);
    });
  });

  it('gives each tab an id that viewRows reads back', () => {
    const t = tabs([ghSrc, lin]);
    expect(new Set(t.map((x) => x.id)).size).toBe(t.length);
    const mine = t.find((x) => x.title === 'Linear: Mine')!;
    expect(ids(viewRows([ghSrc, lin], mine.id, NOW))).toEqual(['LIN-2', 'LIN-3']);
  });
});

describe('the header time', () => {
  const t = (s: number) => new Date(NOW - s * 60_000).toISOString();

  it('is the tab\'s own view time for a plugin view tab', () => {
    const src = plugin('lin', 'Linear', [view('a', 'A', [], { refreshed_at: t(2) }), view('b', 'B', [], { refreshed_at: t(30) }), view('c', 'C', [])]);
    const [, a, b, c] = tabs([src]);
    expect(headerTime([src], a.id)).toBe(t(2));
    expect(headerTime([src], b.id)).toBe(t(30));
    expect(headerTime([src], c.id)).toBeUndefined();
  });

  it('reads "just now" under a minute and an age with ago after', () => {
    expect(refreshedLine(new Date(NOW - 20_000).toISOString(), NOW)).toBe('refreshed just now');
    expect(refreshedLine(t(2), NOW)).toBe('refreshed 2m ago');
  });

  it('is a single view\'s time for a view tab', () => {
    const src = gh([view('my-prs', 'My PRs', [], { refreshed_at: t(2) }), view('assigned-to-me', 'Assigned to me', [], { refreshed_at: t(30) })]);
    expect(headerTime([src], 'gh/my-prs')).toBe(t(2));
  });

  it('for For you reads only the GitHub default views', () => {
    const src = gh([
      view('review-requested', 'Review requested', [], { refreshed_at: t(5) }),
      view('my-prs', 'My PRs', [], { refreshed_at: t(7) }),
      view('assigned-to-me', 'Assigned to me', [], { refreshed_at: t(3) }),
      view('custom', 'Custom', [], { refreshed_at: t(90) }),
    ]);
    const lin = plugin('lin', 'Linear', [view('my-prs', 'My PRs', [], { refreshed_at: t(500) })]);
    expect(headerTime([src, lin], 'for-you')).toBe(t(7));
  });

  it('is absent when no view of the tab has answered', () => {
    const src = gh([view('my-prs', 'My PRs', []), view('review-requested', 'Review requested', []), view('assigned-to-me', 'Assigned to me', [])]);
    expect(headerTime([src], 'for-you')).toBeUndefined();
    expect(headerTime([src], 'gh/my-prs')).toBeUndefined();
  });
});

describe('Refresh now', () => {
  it('targets the GitHub source on For you and a source with the refresh capability on its own tabs', () => {
    const lin = plugin('lin', 'Linear', [view('triage', 'Triage', [])], { capabilities: ['refresh'] });
    const jira = plugin('jira', 'Jira', [view('open', 'Open', [])]);
    const g = gh([view('my-prs', 'My PRs', [])]);
    expect(refreshTarget([g, lin, jira], 'for-you')).toBe('gh');
    expect(refreshTarget([g, lin, jira], 'lin/triage')).toBe('lin');
    expect(refreshTarget([g, lin, jira], 'jira/open')).toBeUndefined();
  });

  it('is not offered on For you when the GitHub source cannot refresh', () => {
    expect(refreshTarget([gh([], { capabilities: [] })], 'for-you')).toBeUndefined();
    expect(refreshTarget([gh([], { capabilities: undefined })], 'for-you')).toBeUndefined();
  });
});

describe('the filters', () => {
  const rows = viewRows(
    [
      gh([
        view('v', 'V', [
          order('acme/api#1', { title: 'Fix the Login redirect', labels: ['bug'] }),
          order('acme/web#2', { title: 'Port the table', repo: 'acme/web', labels: ['Design', 'ux'] }),
          order('acme/web#3', { title: 'Cache lookups', repo: 'acme/web' }),
        ]),
      ]),
    ],
    'gh/v',
    NOW,
  );

  it('narrows by title, case-insensitively', () => {
    expect(ids(filterRows(rows, { query: 'login' }))).toEqual(['acme/api#1']);
    expect(ids(filterRows(rows, { query: 'TABLE' }))).toEqual(['acme/web#2']);
  });

  it('narrows by repo, case-insensitively', () => {
    expect(ids(filterRows(rows, { query: 'ACME/WEB' }))).toEqual(['acme/web#2', 'acme/web#3']);
  });

  it('narrows by label, case-insensitively', () => {
    expect(ids(filterRows(rows, { query: 'design' }))).toEqual(['acme/web#2']);
    expect(ids(filterRows(rows, { query: 'BUG' }))).toEqual(['acme/api#1']);
  });

  it('ignores surrounding space and keeps every row for an empty query', () => {
    expect(ids(filterRows(rows, { query: '  login ' }))).toEqual(['acme/api#1']);
    expect(filterRows(rows, { query: '' })).toHaveLength(3);
    expect(filterRows(rows, {})).toHaveLength(3);
  });

  it('narrows by repo with the repo filter, and the two filters combine', () => {
    expect(ids(filterRows(rows, { repo: 'acme/web' }))).toEqual(['acme/web#2', 'acme/web#3']);
    expect(ids(filterRows(rows, { repo: 'acme/web', query: 'cache' }))).toEqual(['acme/web#3']);
    expect(filterRows(rows, { repo: 'acme/api', query: 'table' })).toEqual([]);
  });

  it('lists each repo present once', () => {
    expect([...repoOptions(rows)].sort()).toEqual(['acme/api', 'acme/web']);
  });
});

describe('the repo of an order', () => {
  it('reduces a GitHub repository URL to owner/repo', () => {
    const byRepo = order('acme/api#3', { repo: 'https://github.com/acme/api' });
    expect(orderRef(byRepo)).toBe('acme/api #3');
    const byUrl = order('x#4', { repo: undefined, url: 'https://github.com/acme/api/pull/4' });
    expect(orderRef(byUrl)).toBe('acme/api #4');
  });

  it('gives no repo for a Linear URL: the ref is the id and the repo filter lists nothing', () => {
    const lin = order('ENG-12', { repo: undefined, url: 'https://linear.app/acme/issue/ENG-12/slug' });
    expect(orderRef(lin)).toBe('ENG-12');
    expect(repoOptions(viewRows([plugin('lin', 'Linear', [view('a', 'A', [lin])])], tabs([plugin('lin', 'Linear', [view('a', 'A', [lin])])])[1].id, NOW))).toEqual([]);
  });
});

describe('Needs you with ships on the orders', () => {
  const PR = 'https://github.com/acme/api/pull/42';
  const mooredPR = (over: Partial<MooredPR> = {}): MooredPR => ({ url: PR, state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, ...over });
  const ship = (over: Partial<Ship> = {}): Ship => ({
    session: 's-sloop',
    name: 'sloop',
    fleet: 'zulu',
    harness: 'claude',
    status: 'moored',
    order_id: '',
    title: '',
    tail: '',
    fleet_color: '',
    launched: '',
    crew_live: 0,
    dir: '',
    repo: '',
    exit_code: null,
    exit_signal: null,
    crew: [],
    prs: [],
    ...over,
  });
  const requested = (over: Partial<Order> = {}) => order('acme/api#42', { pr: pr(), review_requested_at: ago(2 * H), reviewed_since_push: true, ...over });
  const reviewing = (over: Partial<MooredPR> = {}) => ship({ prs: [mooredPR({ reviewing: true, ...over })] });
  const rr = (o: Order) => [gh([view('review-requested', 'Review requested', [o])])];

  it('moves it to Needs you when its moored reviewing ship sees the PR responded, not before', () => {
    expect(ids(forYou(rr(requested()), NOW, [reviewing()]).waiting)).toEqual(['acme/api#42']);
    const g = forYou(rr(requested()), NOW, [reviewing({ responded: true })]);
    expect(ids(g.needsYou)).toEqual(['acme/api#42']);
    expect(g.waiting).toEqual([]);
    expect(g.count).toBe(1);
  });

  it('moves your own PR to Needs you when its moored ship has new feedback', () => {
    const mine = order('acme/api#42', { pr: pr({ review: 'APPROVED', ready: true }) });
    const sources = [gh([view('my-prs', 'My PRs', [mine])])];
    expect(ids(forYou(sources, NOW, []).waiting)).toEqual(['acme/api#42']);
    const g = forYou(sources, NOW, [ship({ prs: [mooredPR({ answer: '/commodore answer', feedback: 1 })] })]);
    expect(ids(g.needsYou)).toEqual(['acme/api#42']);
  });

  it('does not move an order for a ship that is live, since its pill alone does not', () => {
    const live = ship({ status: 'needs_you', prs: [mooredPR({ reviewing: true, responded: true })] });
    const g = forYou(rr(requested()), NOW, [live, reviewing({ responded: true, url: 'https://github.com/acme/api/pull/9' })]);
    expect(ids(g.waiting)).toEqual(['acme/api#42']);
    expect(forYou(rr(requested()), NOW, [live, reviewing({ responded: true })]).needsYou).toHaveLength(1);
  });

  it('counts each order in Needs you once, with or without a ship', () => {
    const other = requested({ id: 'acme/api#43', url: 'https://github.com/acme/api/pull/43' });
    const g = forYou([gh([view('review-requested', 'Review requested', [requested(), other])])], NOW, [reviewing({ responded: true })]);
    expect(ids(g.needsYou)).toEqual(['acme/api#42']);
    expect(ids(g.waiting)).toEqual(['acme/api#43']);
  });

  it('marks the row in a view tab the same way', () => {
    const rows = viewRows(rr(requested()), 'gh/review-requested', NOW, [reviewing({ responded: true })]);
    expect(rows.map((r) => r.needsYou)).toEqual([true]);
    expect(viewRows(rr(requested()), 'gh/review-requested', NOW, [reviewing()]).map((r) => r.needsYou)).toEqual([false]);
  });
});

describe('parent groups in a view tab', () => {
  const issueUrl = (n: number, repo = 'acme/api') => `https://github.com/${repo}/issues/${n}`;
  const issue = (n: number, over: Partial<Order> = {}): Order => order(`acme/api#${n}`, { url: issueUrl(n), ...over });
  const parentOf = (n: number, repo = 'acme/api') => ({ id: `${repo}#${n}`, title: `Epic ${n}`, url: issueUrl(n, repo), repo });
  const kid = (n: number, parent: number, over: Partial<Order> = {}) => issue(n, { parent: parentOf(parent), ...over });
  const assigned = (orders: Order[], more: OrderView[] = []) => [gh([view('assigned-to-me', 'Assigned to me', orders), ...more])];
  const groups = (orders: Order[], ships: Ship[] = [], f = {}) => viewGroups(assigned(orders), 'gh/assigned-to-me', NOW, ships, f);
  const shape = (g: ReturnType<typeof groups>) => g.map((x) => [x.row.order.id, ...x.children.map((c) => c.order.id)]);
  const ship = (over: Partial<Ship> = {}): Ship => ({ session: 's1', name: 'otter', status: 'underway', ...over }) as Ship;

  it('puts children under a parent that is not in the view and builds its row from the parent field', () => {
    const [g] = groups([kid(31, 30), kid(32, 30)]);
    expect(shape([g])).toEqual([['acme/api#30', 'acme/api#31', 'acme/api#32']]);
    expect(g.row.order).toMatchObject({ id: 'acme/api#30', title: 'Epic 30', url: issueUrl(30) });
    expect(orderRef(g.row.order)).toBe('acme/api #30');
    expect(g.row.key).toBe('gh/acme/api#30');
    expect(g.row.inView).toBe(false);
    expect(g.row.reason).toBe('not in this view');
    expect(g.row.order.labels ?? []).toEqual([]);
  });

  it('shows a parent that is in the view once, as its own order, heading the group and leaving its position', () => {
    const parent = issue(30, { labels: ['epic'], author: 'carol', opened_at: ago(3 * D) });
    const g = groups([issue(40), kid(31, 30), parent, issue(41)]);
    expect(shape(g)).toEqual([['acme/api#40'], ['acme/api#30', 'acme/api#31'], ['acme/api#41']]);
    expect(g[1].row.order).toMatchObject({ labels: ['epic'] });
    expect(g[1].row.inView).toBe(true);
    expect(g[1].row.reason).toBe('opened 3d ago · @carol');
  });

  it('gives a group the position of its first child and keeps the children in the answer\'s order', () => {
    expect(shape(groups([kid(31, 30), issue(33), kid(32, 30)]))).toEqual([['acme/api#30', 'acme/api#31', 'acme/api#32'], ['acme/api#33']]);
    expect(shape(groups([issue(33), kid(32, 30), kid(31, 30)]))).toEqual([['acme/api#33'], ['acme/api#30', 'acme/api#32', 'acme/api#31']]);
  });

  it('moves a group up when the view\'s answer puts a child first', () => {
    expect(shape(groups([issue(33), kid(31, 30)])).map((x) => x[0])).toEqual(['acme/api#33', 'acme/api#30']);
    expect(shape(groups([kid(31, 30), issue(33)])).map((x) => x[0])).toEqual(['acme/api#30', 'acme/api#33']);
  });

  it('lets an issue that is both a parent here and a child head its own group and ignores its own parent', () => {
    const g = groups([kid(30, 20), kid(31, 30)]);
    expect(shape(g)).toEqual([['acme/api#30', 'acme/api#31']]);
  });

  it('reads a child as in #n then its view reason, never naming the parent\'s repo', () => {
    const [g] = groups([kid(31, 30, { opened_at: ago(3 * D), author: 'carol' })]);
    expect(g.children[0].reason).toBe('in #30 · opened 3d ago · @carol');
    const across = viewGroups(assigned([issue(31, { parent: parentOf(7, 'acme/web') })]), 'gh/assigned-to-me', NOW, [], {});
    expect(across[0].children[0].reason).toMatch(/^in #7(?: · |$)/);
    expect(across[0].children[0].reason).not.toContain('acme/web');
  });

  it('keeps For you flat and says in #n, without the repo', () => {
    const src = assigned([kid(31, 30), issue(33, { parent: parentOf(7, 'acme/web') })]);
    const flat = viewGroups(src, 'for-you', NOW, [], {});
    expect(flat.map((x) => [x.row.order.id, x.children.length])).toEqual([['acme/api#31', 0], ['acme/api#33', 0]]);
    expect(flat[0].row.reason).toContain('in #30');
    expect(flat[1].row.reason).toContain('in #7');
    expect(flat[1].row.reason).not.toContain('acme/web');
    expect(forYou(src, NOW).waiting[0].reason).toContain('in #30');
  });

  it('does not group a pull request that names a parent', () => {
    const g = groups([issue(31, { pr: pr(), parent: parentOf(30) }), issue(32)]);
    expect(shape(g)).toEqual([['acme/api#31'], ['acme/api#32']]);
  });

  it('leaves the tab count and the repo options to the view\'s own orders', () => {
    const src = assigned([kid(31, 30), issue(32, { parent: parentOf(7, 'acme/web') }), issue(30), kid(33, 30)]);
    expect(tabs(src).find((t) => t.id === 'gh/assigned-to-me')?.count).toBe(4);
    const rows = viewRows(src, 'gh/assigned-to-me', NOW);
    expect(ids(rows)).toEqual(['acme/api#31', 'acme/api#32', 'acme/api#30', 'acme/api#33']);
    expect(repoOptions(rows)).toEqual(['acme/api']);
    const lone = assigned([kid(31, 30)]);
    expect(viewGroups(lone, 'gh/assigned-to-me', NOW, [], {})[0].row.order.id).toBe('acme/api#30');
    expect(tabs(lone).find((t) => t.id === 'gh/assigned-to-me')?.count).toBe(1);
  });

  it('carries High when a child is hot and not otherwise', () => {
    expect(groups([kid(31, 30), kid(32, 30, { hot: true })])[0].high).toBe(true);
    expect(groups([kid(31, 30), kid(32, 30)])[0].high).toBe(false);
  });

  describe('the ship count', () => {
    const live = (over: Partial<Ship>) => ship({ url: issueUrl(31), ...over });
    const count = (ships: Ship[]) => groups([kid(31, 30), kid(32, 30)], ships)[0].ships;

    it('counts a ship by its url, an issue, a pr or its link, once each', () => {
      expect(count([ship({ url: issueUrl(31) })])).toBe(1);
      expect(count([ship({ session: 'a', url: issueUrl(31) }), ship({ session: 'b', url: 'https://github.com/acme/api/issues/9', issues: [issueUrl(9), issueUrl(32)] })])).toBe(2);
      expect(count([ship({ prs: [{ url: issueUrl(31) }] as Ship['prs'] })])).toBe(1);
      expect(count([ship({ link: issueUrl(32) })])).toBe(1);
    });

    describe('across stations', () => {
      afterEach(() => void (thisStation.value = ''));

      it("counts another station's ship, whether or not it was launched from this station's order", () => {
        thisStation.value = SELF;
        expect(count([live({ session: 'a', station: STUDIO, order_station: SELF }), live({ session: 'b', station: STUDIO })])).toBe(2);
      });

      it("counts a ship of this station launched from another station's order", () => {
        thisStation.value = STUDIO;
        expect(count([live({ session: 'a', station: STUDIO, order_station: SELF }), live({ session: 'b', station: STUDIO })])).toBe(2);
      });

      it("counts, for another station's source, every station's ships on the order", () => {
        thisStation.value = SELF;
        const far = assigned([kid(31, 30), kid(32, 30)]).map((s) => ({ ...s, station: STUDIO }));
        const ships = [
          live({ session: 'theirs', station: STUDIO }),
          live({ session: 'theirs-too', station: STUDIO }),
          live({ session: 'sent-there', station: SELF, order_station: STUDIO }),
          live({ session: 'ours', station: SELF }),
          live({ session: 'sent-here', station: STUDIO, order_station: SELF }),
        ];
        expect(viewGroups(far, 'gh/assigned-to-me', NOW, ships, {})[0].ships).toBe(5);
      });
    });

    it('counts a ship that holds two children once', () => {
      expect(count([ship({ url: issueUrl(31), issues: [issueUrl(31), issueUrl(32)] })])).toBe(1);
    });

    it('compares urls lower-case and without a trailing slash', () => {
      expect(count([ship({ url: `${issueUrl(31).toUpperCase()}/` })])).toBe(1);
    });

    it.each(['underway', 'needs_you', 'moored'])('counts a %s ship', (status) => {
      expect(count([live({ status: status as Ship['status'] })])).toBe(1);
    });

    it.each(['anchored', 'sailing_off'])('does not count a %s ship', (status) => {
      expect(count([live({ status: status as Ship['status'] })])).toBe(0);
    });

    it('does not count a ship on another url', () => {
      expect(count([ship({ url: issueUrl(99) })])).toBe(0);
    });
  });

  describe('the filters', () => {
    const orders = [kid(31, 30, { title: 'Rotate keys', labels: ['docs'] }), kid(32, 30, { title: 'Port table' }), issue(30, { title: 'Epic umbrella' }), issue(33, { title: 'Docs loose' })];

    it('brings the parent of a shown child even when the parent does not match', () => {
      const g = groups(orders, [], { query: 'rotate' });
      expect(shape(g)).toEqual([['acme/api#30', 'acme/api#31']]);
    });

    it('counts only the shown children', () => {
      expect(groups(orders, [], { query: 'docs' }).map((x) => x.children.length)).toEqual([1, 0]);
    });

    it('shows a parent that matches but has no shown child as a loose row', () => {
      const g = groups(orders, [], { query: 'umbrella' });
      expect(shape(g)).toEqual([['acme/api#30']]);
      expect(g[0].children).toEqual([]);
    });

    it('brings a parent outside the view for a shown child, and never alone', () => {
      const out = [kid(31, 20, { repo: 'acme/web' }), kid(32, 20)];
      expect(shape(groups(out, [], { repo: 'acme/web' }))).toEqual([['acme/api#20', 'acme/api#31']]);
      expect(groups(out, [], { query: 'Epic 20' })).toEqual([]);
    });
  });

  describe('launching and selecting a parent', () => {
    it('leaves the arrow off a parent no view of the source holds and keeps it where a view holds it', () => {
      expect(groups([kid(31, 30)])[0].row.launchable).toBe(false);
      const other = view('custom', 'Custom', [issue(30)]);
      const held = viewGroups(assigned([kid(31, 30)], [other]), 'gh/assigned-to-me', NOW, [], {});
      expect(held[0].row.launchable).toBe(true);
      expect(groups([issue(30), kid(31, 30)])[0].row.launchable).toBe(true);
      expect(groups([issue(33)])[0].row.launchable).toBe(true);
    });

    it('launches a held parent with the held order\'s text and still gives it no labels', () => {
      const other = view('custom', 'Custom', [issue(30, { text: 'Roll out key rotation in full.', labels: ['epic'] })]);
      const [g] = viewGroups(assigned([kid(31, 30)], [other]), 'gh/assigned-to-me', NOW, [], {});
      expect(launchRef(g.row).text).toBe('Roll out key rotation in full.');
      expect(g.row.order.labels ?? []).toEqual([]);
    });

    it('finds a parent outside the view by its key for the detail pane', () => {
      const src = assigned([kid(31, 30)]);
      const row = selectedRow(src, 'gh/assigned-to-me', withSelectedOrder('', 'gh/acme/api#30'), NOW);
      expect(row?.order).toMatchObject({ title: 'Epic 30', url: issueUrl(30) });
      expect(row?.inView).toBe(false);
      expect(row?.launchable).toBe(false);
    });
  });
});

describe('stack groups in a view tab', () => {
  const stackUrl = (n: number, repo = 'acme/api') => `https://github.com/${repo}/stack/${n}`;
  const S = stackUrl(7);
  const layer = (n: number, position: number, over: Partial<Order> = {}, stackN = 7): Order =>
    order(`acme/api#${n}`, { pr: pr(), stack: { number: stackN, url: stackUrl(stackN), position, size: 3 }, author: 'alice', ...over });
  const loose = (n: number, over: Partial<Order> = {}): Order => order(`acme/api#${n}`, { pr: pr(), ...over });
  const review = (orders: Order[], more: OrderView[] = []) => [gh([view('review-requested', 'Review requested', orders), ...more])];
  const groups = (orders: Order[], ships: Ship[] = [], f = {}) => viewGroups(review(orders), 'gh/review-requested', NOW, ships, f);
  const shape = (g: ReturnType<typeof groups>) => g.map((x) => [x.row.order.id, ...x.children.map((c) => c.order.id)]);
  const ship = (over: Partial<Ship> = {}): Ship => ({ session: 's1', name: 'otter', status: 'underway', ...over }) as Ship;
  const three = [layer(41, 1), layer(42, 2), layer(43, 3)];

  it('puts the layers under a Stack #N row keyed by the stack URL, with the layers\' repo', () => {
    const [g] = groups(three);
    expect(shape([g])).toEqual([[S, 'acme/api#41', 'acme/api#42', 'acme/api#43']]);
    expect(g.row.order).toMatchObject({ id: S, url: S, title: 'Stack #7' });
    expect(repoName(g.row.order)).toBe('acme/api');
    expect(g.row.key).toBe(`gh/${S}`);
    expect(orderRef(g.row.order)).toBe('acme/api');
    expect(g.row.source).toBe('gh');
  });

  it('says in the stack group header that the stack conflicts with its base as a whole, naming the base', () => {
    const conflicting = [1, 2, 3].map((p) => layer(40 + p, p, { stack: { number: 7, url: S, position: p, size: 3, conflicts_with_base: 'main' } }));
    const [g] = groups(conflicting);
    expect(stackGroupLine(g)).toContain('conflicts with main as a whole');
    expect(stackGroupLine(g, true)).toContain('main');
    expect(stackGroupLine(g, true)!.length).toBeLessThan(stackGroupLine(g)!.length);
  });

  it('says nothing about the base in the header of a stack that merges cleanly', () => {
    expect(stackGroupLine(groups(three)[0])).toBeNull();
  });

  it('marks the row as a stack row that never says not in this view, and leaves the layers actionable', () => {
    const [g] = groups(three);
    expect(g.row.stackRow).toBe(true);
    expect(g.row.reason).not.toContain('not in this view');
    expect(g.children.every((c) => !c.stackRow && c.launchable)).toBe(true);
    expect(groups([loose(50)])[0].row.stackRow).toBeFalsy();
  });

  it('is not counted in the tab and leaves the repo options to the orders', () => {
    const src = review([...three, loose(50)]);
    expect(viewGroups(src, 'gh/review-requested', NOW, [], {}).map((x) => x.row.order.id)).toEqual([S, 'acme/api#50']);
    expect(tabs(src).find((t) => t.id === 'gh/review-requested')?.count).toBe(4);
    expect(repoOptions(viewRows(src, 'gh/review-requested', NOW))).toEqual(['acme/api']);
  });

  it('finds the stack row by its key for the detail pane', () => {
    const row = selectedRow(review(three), 'gh/review-requested', withSelectedOrder('', `gh/${S}`), NOW);
    expect(row?.order).toMatchObject({ id: S, title: 'Stack #7' });
  });

  it('lists the layers bottom first whatever order the answer gives', () => {
    expect(shape(groups([layer(43, 3), layer(41, 1), layer(42, 2)]))).toEqual([[S, 'acme/api#41', 'acme/api#42', 'acme/api#43']]);
  });

  it('hides merged layers, still shows a closed one, and counts only the shown layers', () => {
    const g = groups([layer(41, 1, { pr: pr({ state: 'MERGED' }) }), layer(42, 2, { pr: pr({ state: 'CLOSED' }) }), layer(43, 3)]);
    expect(shape(g)).toEqual([[S, 'acme/api#42', 'acme/api#43']]);
  });

  it('lists only the layers the view holds and still groups a lone one', () => {
    expect(shape(groups([layer(42, 2)]))).toEqual([[S, 'acme/api#42']]);
  });

  it('shows no group when every layer is merged or filtered out', () => {
    const merged = [layer(41, 1, { pr: pr({ state: 'MERGED' }) }), layer(42, 2, { pr: pr({ state: 'MERGED' }) })];
    expect(shape(groups([...merged, loose(50)]))).toEqual([['acme/api#50']]);
    expect(groups(three, [], { query: 'nothing matches' })).toEqual([]);
  });

  it('lists only the layers the filter matches', () => {
    const orders = [layer(41, 1, { title: 'Add the store' }), layer(42, 2, { title: 'Wire the API' }), layer(43, 3, { title: 'Store page' })];
    expect(shape(groups(orders, [], { query: 'store' }))).toEqual([[S, 'acme/api#41', 'acme/api#43']]);
  });

  it('groups a view\'s issues by parent and its PRs by stack, and leaves PRs without a stack loose', () => {
    const kid = order('acme/api#31', { url: 'https://github.com/acme/api/issues/31', parent: { id: 'acme/api#30', title: 'Epic', url: 'https://github.com/acme/api/issues/30', repo: 'acme/api' } });
    const src = [gh([view('custom', 'Custom', [layer(42, 2), kid, loose(50), layer(41, 1)])])];
    const g = viewGroups(src, 'gh/custom', NOW, [], {});
    expect(shape(g)).toEqual([[S, 'acme/api#41', 'acme/api#42'], ['acme/api#30', 'acme/api#31'], ['acme/api#50']]);
  });

  it('keeps two stacks apart by their URL', () => {
    const g = groups([layer(41, 1), layer(61, 1, {}, 8), layer(42, 2)]);
    expect(shape(g)).toEqual([[S, 'acme/api#41', 'acme/api#42'], [stackUrl(8), 'acme/api#61']]);
  });

  describe('the order', () => {
    it('places a stack where its first shown layer sits and keeps loose PRs where they are', () => {
      expect(shape(groups([loose(50), layer(43, 3), loose(51), layer(41, 1)])).map((x) => x[0])).toEqual(['acme/api#50', S, 'acme/api#51']);
      expect(shape(groups([layer(43, 3), loose(50), layer(41, 1)])).map((x) => x[0])).toEqual([S, 'acme/api#50']);
    });

    it('does not let a hidden first layer hold the stack\'s place', () => {
      const g = groups([layer(41, 1, { pr: pr({ state: 'MERGED' }) }), loose(50), layer(42, 2)]);
      expect(shape(g).map((x) => x[0])).toEqual(['acme/api#50', S]);
    });
  });

  describe('For you and the reason lines', () => {
    it('says in stack #N where an issue says in #N', () => {
      expect(parentNote(layer(41, 1))).toBe('in stack #7');
    });

    it('keeps For you flat with the note on each layer', () => {
      const src = review(three);
      const flat = viewGroups(src, 'for-you', NOW, [], {});
      expect(flat.map((x) => x.children.length)).toEqual([0, 0, 0]);
      expect(flat.every((x) => x.row.reason.startsWith('in stack #7 · '))).toBe(true);
      expect(forYou(src, NOW).needsYou.every((r) => r.reason.startsWith('in stack #7 · '))).toBe(true);
    });

    it('reads a layer under its stack row as in stack #N then its view reason', () => {
      const [g] = groups([layer(41, 1, { opened_at: ago(3 * D) })]);
      expect(g.children[0].reason).toBe('in stack #7 · opened 3d ago · @alice');
    });

    it('strips the note from a For you reason', () => {
      expect(withoutParentNote('in stack #7 · review requested 2h ago · @alice')).toBe('review requested 2h ago · @alice');
      expect(withoutParentNote('in stack #7')).toBe('');
    });

    it('counts each layer of a review-requested stack once in Needs you', () => {
      const g = forYou(review(three), NOW);
      expect(g.needsYou).toHaveLength(3);
      expect(g.count).toBe(3);
      expect(g.needsYou.every((r) => r.reason.startsWith('in stack #7'))).toBe(true);
    });
  });

  describe('the collapsed summary', () => {
    const on = (url: string, over: Partial<Ship> = {}) => ship({ url, ...over });
    const count = (ships: Ship[]) => groups(three, ships)[0].ships;

    it('carries High when a shown layer is hot and not otherwise', () => {
      expect(groups([layer(41, 1), layer(42, 2, { hot: true })])[0].high).toBe(true);
      expect(groups(three)[0].high).toBe(false);
    });

    it('counts a ship whose url is the stack URL and that has no prs yet', () => {
      expect(count([on(S)])).toBe(1);
    });

    it('counts a ship on the stack that also holds layers once, and ships on layers each once', () => {
      expect(count([on(S, { prs: [{ url: 'https://github.com/acme/api/pull/41' }, { url: 'https://github.com/acme/api/pull/42' }] as Ship['prs'] })])).toBe(1);
      expect(count([on('https://github.com/acme/api/pull/41', { session: 'a' }), on(S, { session: 'b' })])).toBe(2);
    });

    it('does not count a ship on another stack or one that is not carrying', () => {
      expect(count([on(S), on(stackUrl(8), { session: 'b' }), on(S, { session: 'c', status: 'anchored' })])).toBe(1);
    });
  });
});

describe('launching and showing ships on a GitHub stack', () => {
  const S = 'https://github.com/acme/api/stack/7';
  const prUrl = (n: number) => `https://github.com/acme/api/pull/${n}`;
  const layer = (n: number, position: number, over: Partial<Order> = {}): Order =>
    order(`acme/api#${n}`, { pr: pr(), stack: { number: 7, url: S, position, size: 3 }, author: 'alice', review_requested_at: ago(2 * H), reviewed_since_push: false, ...over });
  const three = [layer(41, 1), layer(42, 2), layer(43, 3)];
  const groupOf = (orders: Order[], ships: Ship[] = [], f = {}) => viewGroups([gh([view('review-requested', 'Review requested', orders)])], 'gh/review-requested', NOW, ships, f)[0];
  const ship = (over: Partial<Ship> = {}): Ship => ({ session: 's1', name: 'otter', status: 'moored', launched: ago(H), ...over }) as Ship;
  const prs = (urls: number[], over: Partial<MooredPR> = {}): MooredPR[] => urls.map((n) => ({ url: prUrl(n), state: 'OPEN', review: '', checks: '', mergeable: '', conflicts: false, ...over }));

  describe("the stack row's launch", () => {
    it('is the stack on the bottom open shown layer, titled Stack #N and filled with the stack URL', () => {
      const g = groupOf([layer(41, 1, { pr: pr({ state: 'CLOSED' }) }), layer(43, 3), layer(42, 2)]);
      expect(g.row.launchable).toBe(true);
      expect(launchRef(g.row)).toEqual({ source: 'gh', id: 'acme/api#42', title: 'Stack #7', text: S, stack: true, pr: true });
    });

    it('skips a bottom layer the filter hides', () => {
      const g = groupOf(three, [], { query: 'acme/api#43' });
      expect(launchRef(g.row)).toMatchObject({ id: 'acme/api#43', stack: true });
    });

    it("sends the stack launch from the row and leaves a layer's own launch on that PR alone", () => {
      const g = groupOf(three);
      expect(launchRef(g.row)).toMatchObject({ stack: true });
      expect(launchRef(g.children[1])).toMatchObject({ source: 'gh', id: 'acme/api#42', title: 'Title of acme/api#42' });
      expect(launchRef(g.children[1])).not.toHaveProperty('stack');
    });
  });

  describe("the dialog's lines", () => {
    it('says Reviewing stack #7 · 3 PRs when the layers are not the viewer\'s', () => {
      expect(stackLaunchLines(groupOf(three), [], 'fake-viewer')).toEqual(['Reviewing stack #7 · 3 PRs']);
    });

    it("counts only the open shown layers the viewer didn't author", () => {
      const g = groupOf([layer(41, 1, { pr: pr({ state: 'CLOSED' }) }), layer(42, 2, { author: 'fake-viewer' }), layer(43, 3), layer(44, 4)]);
      expect(stackLaunchLines(g, [], 'fake-viewer')).toEqual(['Reviewing stack #7 · 2 PRs']);
    });

    it("says nothing about reviewing a stack of the viewer's own PRs", () => {
      const own = three.map((o) => ({ ...o, author: 'fake-viewer' }));
      expect(stackLaunchLines(groupOf(own), [], 'fake-viewer')).toEqual([]);
      expect(stackLaunchLines(groupOf(three), [], 'fake-viewer')).toHaveLength(1);
    });

    it('counts every layer as not yours when the source serves no viewer', () => {
      expect(stackLaunchLines(groupOf(three), [], undefined)).toEqual(['Reviewing stack #7 · 3 PRs']);
    });

    it('warns once per layer that has a ship, naming the PR and the ship, bottom first', () => {
      const ships = [ship({ name: 'otter', session: 'a', url: prUrl(43) }), ship({ name: 'heron', session: 'b', url: prUrl(42) })];
      expect(stackLaunchLines(groupOf(three, ships), ships, 'fake-viewer')).toEqual(['Reviewing stack #7 · 3 PRs', 'PR #42 already has ship heron', 'PR #43 already has ship otter']);
    });

    it('warns for every layer a ship on the stack URL holds, and for none an anchored ship held', () => {
      const lines = stackLaunchLines(groupOf(three, [ship({ url: S })]), [ship({ url: S })], 'alice');
      expect(lines).toEqual(['PR #41 already has ship otter', 'PR #42 already has ship otter', 'PR #43 already has ship otter']);
      const gone = [ship({ url: S, status: 'anchored' })];
      expect(stackLaunchLines(groupOf(three, gone), gone, 'alice')).toEqual([]);
    });
  });

  describe("the stack row's ship", () => {
    const rowOf = (ships: Ship[], orders = three, viewer = 'fake-viewer') => groupRowActions(ships, groupOf(orders, ships), viewer);
    const pill = (a: RowAction) => {
      if (a.kind !== 'ship') throw new Error(`expected a ship pill, got ${a.kind}`);
      return a;
    };

    it('is the launch arrow when no ship holds the layers, and the ship once one does', () => {
      expect(rowOf([]).row).toEqual({ kind: 'launch' });
      expect(pill(rowOf([ship({ url: S })]).row).ship.name).toBe('otter');
    });

    describe('across stations', () => {
      afterEach(() => void (thisStation.value = ''));

      const asking = (over: Partial<Ship>) => ship({ url: S, prs: prs([41], { reviewing: true, responded: true }), ...over });

      it("is another station's own ship, with no action", () => {
        thisStation.value = SELF;
        const a = pill(rowOf([asking({ name: 'theirs', station: STUDIO })]).row);
        expect(a.ship.name).toBe('theirs');
        expect(a.again).toBeNull();
      });

      it("is a ship of this station that works another station's order, with no action", () => {
        thisStation.value = STUDIO;
        const a = pill(rowOf([asking({ name: 'borrowed', station: STUDIO, order_station: SELF })]).row);
        expect(a.ship.name).toBe('borrowed');
        expect(a.again).toBeNull();
      });

      it("has no launch line for a layer only another station's own ship holds", () => {
        thisStation.value = SELF;
        const ships = [ship({ name: 'theirs', url: prUrl(42), station: STUDIO, status: 'underway' })];
        expect(stackLaunchLines(groupOf(three, ships), ships, 'fake-viewer')).toEqual(['Reviewing stack #7 · 3 PRs']);
      });
    });

    it('is the ship\'s pill when its url is the stack URL, and each layer shows the same ship', () => {
      const s = ship({ url: S, status: 'underway' });
      const a = rowOf([s]);
      expect(pill(a.row)).toMatchObject({ ship: s, word: 'Underway', again: null });
      expect(a.children.map((c) => pill(c).ship)).toEqual([s, s, s]);
    });

    it('is the ship\'s pill when it carries every open layer one by one', () => {
      const s = ship({ url: prUrl(41), status: 'underway', prs: prs([41, 42, 43]) });
      expect(pill(rowOf([s]).row).ship).toBe(s);
    });

    it('stays the launch arrow while no one ship holds every open layer', () => {
      const a = ship({ session: 'a', url: prUrl(41), status: 'underway' });
      const b = ship({ session: 'b', url: prUrl(42), status: 'underway' });
      const some = ship({ session: 'c', url: prUrl(41), status: 'underway', prs: prs([41, 42]) });
      expect(rowOf([a, b]).row).toEqual({ kind: 'launch' });
      expect(rowOf([some]).row).toEqual({ kind: 'launch' });
      expect(pill(rowOf([ship({ url: S })]).row).ship.name).toBe('otter');
    });

    it('needs only the open shown layers: a closed layer the ship lacks does not stop the pill', () => {
      const orders = [layer(41, 1, { pr: pr({ state: 'CLOSED' }) }), layer(42, 2), layer(43, 3)];
      const s = ship({ url: prUrl(42), status: 'underway', prs: prs([42, 43]) });
      expect(pill(rowOf([s], orders).row).ship).toBe(s);
    });

    describe('when a layer needs you again', () => {
      const responded = [...prs([41], { reviewing: true }), ...prs([42], { reviewing: true, responded: true }), ...prs([43], { reviewing: true })];

      it('shows Re-review stack on the stack row with the stack URL, and none on the layers, for a reviewing ship', () => {
        const a = rowOf([ship({ url: S, prs: responded })]);
        expect(pill(a.row).again).toEqual({ kind: 'rereview', url: S });
        expect(a.children.map((c) => pill(c).again)).toEqual([null, null, null]);
      });

      it('shows Re-review stack when the layers are requested again and none is responded', () => {
        const a = rowOf([ship({ url: S, prs: prs([41, 42, 43], { reviewing: true }) })]);
        expect(pill(a.row).again).toEqual({ kind: 'rereview', url: S });
        expect(a.children.map((c) => pill(c).again)).toEqual([null, null, null]);
      });

      it('shows nothing for a ship that is not moored', () => {
        const a = rowOf([ship({ url: S, status: 'needs_you', prs: responded })]);
        expect(pill(a.row).again).toBeNull();
      });

      it('shows nothing when you reviewed since every push', () => {
        const done = three.map((o) => ({ ...o, reviewed_since_push: true }));
        expect(pill(rowOf([ship({ url: S, prs: prs([41, 42, 43], { reviewing: true }) })], done).row).again).toBeNull();
      });

      it('shows Wake for your own stack, on the stack row alone', () => {
        const own = three.map((o) => ({ ...o, author: 'fake-viewer', review_requested_at: undefined }));
        const mine = prs([41, 42, 43], { answer: '/commodore answer', feedback: 2 });
        const a = rowOf([ship({ url: S, prs: mine })], own);
        expect(pill(a.row).again).toEqual({ kind: 'wake', stack: S });
        expect(a.children.map((c) => pill(c).again)).toEqual([null, null, null]);
      });

      it('shows Wake with the GitHub stack URL for a ship that holds the layers through its PRs under another url', () => {
        const own = three.map((o) => ({ ...o, author: 'fake-viewer', review_requested_at: undefined }));
        const mine = prs([41, 42, 43], { answer: '/commodore answer', feedback: 2 });
        const a = rowOf([ship({ url: 'https://github.com/acme/api/issues/9', prs: mine })], own);
        expect(pill(a.row).again).toEqual({ kind: 'wake', stack: S });
        expect(a.children.map((c) => pill(c).again)).toEqual([null, null, null]);
      });

      it('shows no Wake on your own stack when no layer has feedback', () => {
        const own = three.map((o) => ({ ...o, author: 'fake-viewer', review_requested_at: undefined }));
        expect(pill(rowOf([ship({ url: S, prs: prs([41, 42, 43], { answer: '/commodore answer' }) })], own).row).again).toBeNull();
      });
    });
  });
});

describe('the stored expanded parents', () => {
  it('keeps tabs whose value is a list of strings and drops the rest', () => {
    expect(parseExpanded(JSON.stringify({ a: ['x', 'y'], b: 'x', c: [1], d: null, e: { 0: 'x' } }))).toEqual({ a: ['x', 'y'] });
  });

  it('reads nothing as collapsed, without throwing', () => {
    for (const raw of [null, '', 'not json', '[]', '7', 'null']) expect(parseExpanded(raw)).toEqual({});
  });
});

describe('Select on an issue tab', () => {
  const issueUrl = (n: number, repo = 'acme/api') => `https://github.com/${repo}/issues/${n}`;
  const issue = (n: number, over: Partial<Order> = {}): Order => order(`acme/api#${n}`, { url: issueUrl(n), ...over });
  const parentOf = (n: number, repo = 'acme/api') => ({ id: `${repo}#${n}`, title: `Epic ${n}`, url: issueUrl(n, repo), repo });
  const kid = (n: number, parent: number, over: Partial<Order> = {}) => issue(n, { parent: parentOf(parent), ...over });
  const prOrder = (n: number, over: Partial<Order> = {}): Order => order(`acme/api#${n}`, { url: `https://github.com/acme/api/pull/${n}`, pr: pr(), ...over });
  const TAB = 'gh/assigned-to-me';
  const ghOf = (orders: Order[]) => [gh([view('assigned-to-me', 'Assigned to me', orders)])];
  const rowsOf = (orders: Order[]) => viewGroups(ghOf(orders), TAB, NOW, [], {}).flatMap((g) => [g.row, ...g.children]);
  const rowOf = (orders: Order[], id: string): OrderRow => rowsOf(orders).find((r) => r.order.id === id)!;
  const none = new Set<string>();

  describe('which tabs offer it', () => {
    it('offers it on a GitHub tab of issues', () => {
      expect(isIssueTab(ghOf([issue(1), issue(2)]), TAB)).toBe(true);
    });

    it('does not offer it on a tab of pull requests', () => {
      expect(isIssueTab(ghOf([prOrder(1), prOrder(2)]), TAB)).toBe(false);
    });

    it('does not offer it on a tab that mixes issues and pull requests', () => {
      expect(isIssueTab(ghOf([issue(1), prOrder(2)]), TAB)).toBe(false);
    });

    it('does not offer it on For you, even when every order there is an issue', () => {
      expect(isIssueTab(ghOf([issue(1)]), 'for-you')).toBe(false);
    });

    it('does not offer it on an empty tab or an unknown tab', () => {
      expect(isIssueTab(ghOf([]), TAB)).toBe(false);
      expect(isIssueTab(ghOf([issue(1)]), 'gh/nope')).toBe(false);
    });

    it('does not offer it on another plugin\'s tab of issue-shaped orders', () => {
      const src = [plugin('jira', 'Jira', [view('mine', 'Mine', [issue(1)])])];
      expect(isIssueTab(src, 'jira/mine')).toBe(false);
    });
  });

  describe('which rows can be checked', () => {
    it('checks a loose issue with a url, named by its repo and number', () => {
      expect(boxState(rowOf([issue(5)], 'acme/api#5'), none)).toEqual({ disabled: false, label: 'Select acme/api #5' });
    });

    it('disables a child row inside a group and names why', () => {
      const orders = [kid(31, 30)];
      expect(boxState(rowOf(orders, 'acme/api#31'), none)).toEqual({ disabled: true, label: 'acme/api #31 already has a parent' });
    });

    it('disables a group head that has a parent of its own', () => {
      const orders = [kid(30, 20), kid(31, 30)];
      expect(boxState(rowOf(orders, 'acme/api#30'), none)).toMatchObject({ disabled: true, label: 'acme/api #30 already has a parent' });
    });

    it('says in #n on a parented head the filter turns into a loose row', () => {
      const [g] = viewGroups(ghOf([kid(30, 20), kid(31, 30)]), TAB, NOW, [], { query: kid(30, 20).title });
      expect(g.children).toEqual([]);
      expect(g.row.reason).toMatch(/^in #20(?: · |$)/);
    });

    it('says in #n on a group head that has a parent, in its reason', () => {
      const head = viewGroups(ghOf([kid(30, 20), kid(31, 30)]), TAB, NOW, [], {})[0];
      expect(head.row.reason).toMatch(/^in #20(?: · |$)/);
    });

    it('does not check an order with no url', () => {
      const noUrl = order('acme/api#6', { url: undefined });
      expect(boxState(rowOf([noUrl], 'acme/api#6'), none).disabled).toBe(true);
    });

    it('checks a group head that no view lists, since its own parent is unknown here', () => {
      const [g] = viewGroups(ghOf([kid(31, 30)]), TAB, NOW, [], {});
      expect(g.row.inView).toBe(false);
      expect(boxState(g.row, none)).toEqual({ disabled: false, label: 'Select acme/api #30' });
    });

    it('checks a group head that is in the view and has no parent', () => {
      expect(boxState(rowOf([issue(30), kid(31, 30)], 'acme/api#30'), none).disabled).toBe(false);
    });

    it('tells two repos\' issues of one number apart in the label', () => {
      const other = order('acme/web#5', { url: issueUrl(5, 'acme/web'), repo: 'acme/web' });
      expect(boxState(rowOf([issue(5), other], 'acme/web#5'), none).label).toBe('Select acme/web #5');
    });

    describe('the cap of 50', () => {
      const many = Array.from({ length: 52 }, (_, i) => issue(i + 1));
      const rows = rowsOf(many);
      const first50 = new Set(rows.slice(0, 50).map((r) => r.key));

      it('leaves every box open below the cap', () => {
        const checked = new Set(rows.slice(0, 49).map((r) => r.key));
        expect(rows.every((r) => !boxState(r, checked).disabled)).toBe(true);
      });

      it('disables the unchecked boxes at 50 and keeps the checked ones open to uncheck', () => {
        expect(boxState(rows[50], first50).disabled).toBe(true);
        expect(boxState(rows[51], first50).disabled).toBe(true);
        expect(boxState(rows[0], first50).disabled).toBe(false);
        expect(boxState(rows[49], first50).disabled).toBe(false);
      });
    });
  });

  describe('the checked set', () => {
    it('drops an order a refresh removed and keeps the rest', () => {
      const rows = rowsOf([issue(1), issue(2), issue(3)]);
      const checked = new Set(rows.map((r) => r.key));
      const after = keepChecked(checked, rowsOf([issue(1), issue(3)]));
      expect([...after].sort()).toEqual(['gh/acme/api#1', 'gh/acme/api#3']);
    });

    it('drops an order a refresh gave a parent', () => {
      const checked = new Set(['gh/acme/api#2']);
      expect([...keepChecked(checked, rowsOf([kid(2, 9)]))]).toEqual([]);
    });

    it('keeps a row the filter hides, so the count still includes it', () => {
      const orders = [issue(1, { title: 'alpha' }), issue(2, { title: 'beta' })];
      const hidden = filterRows(viewRows(ghOf(orders), TAB, NOW), { query: 'alpha' });
      expect(ids(hidden)).toEqual(['acme/api#1']);
      const all = rowsOf(orders);
      const checked = new Set(['gh/acme/api#2']);
      expect([...keepChecked(checked, all)]).toEqual(['gh/acme/api#2']);
    });

    describe('selection, the effective state a render stores', () => {
      const rowsA = rowsOf([issue(1), issue(2)]);
      const on: SelectState = { fleet: 'zulu', tab: TAB, on: true, checked: new Set(['gh/acme/api#1']) };
      const ctx = { tab: TAB, fleet: 'zulu', rows: rowsA, issueTab: true };

      it('returns the same state when nothing changed', () => {
        expect(selection(on, ctx)).toBe(on);
      });

      it('ends Select mode when the tab changed without choose, and does not bring it back on return', () => {
        const away = selection(on, { ...ctx, tab: 'for-you', issueTab: false });
        expect(away).toMatchObject({ on: false, tab: 'for-you' });
        const back = selection(away, ctx);
        expect(back.on).toBe(false);
        expect([...back.checked]).toEqual([]);
      });

      it('ends Select mode on a fleet round trip that drops the tab', () => {
        const other = selection(on, { ...ctx, fleet: 'yankee', tab: 'for-you', issueTab: false });
        const back = selection(other, ctx);
        expect(back).toMatchObject({ on: false, fleet: 'zulu', tab: TAB });
        expect([...back.checked]).toEqual([]);
      });

      it('turns Select off when the tab stops being an issue tab, and stays off when it regains it', () => {
        const lost = selection(on, { ...ctx, issueTab: false });
        expect(lost).toMatchObject({ on: false });
        expect([...lost.checked]).toEqual([]);
        expect(selection(lost, ctx).on).toBe(false);
      });

      it('prunes a check whose order a refresh removed', () => {
        const next = selection(on, { ...ctx, rows: rowsOf([issue(2)]) });
        expect(next.on).toBe(true);
        expect([...next.checked]).toEqual([]);
      });
    });

    describe('selectableRows', () => {
      it('lists the tab\'s rows with a synthesized parent just above its first child', () => {
        const rows = selectableRows(ghOf([issue(1), kid(31, 30), issue(2), kid(32, 30)]), TAB, NOW, []);
        expect(rows.map((r) => r.order.id)).toEqual(['acme/api#1', 'acme/api#30', 'acme/api#31', 'acme/api#2', 'acme/api#32']);
        expect(rows[1].inView).toBe(false);
      });

      it('lists an in-view parent once, in the tab\'s order', () => {
        const rows = selectableRows(ghOf([issue(2), issue(30), kid(31, 30)]), TAB, NOW, []);
        expect(rows.map((r) => r.order.id)).toEqual(['acme/api#2', 'acme/api#30', 'acme/api#31']);
      });
    });

    describe('switching tab or fleet', () => {
      const on: SelectState = { fleet: 'zulu', tab: TAB, on: true, checked: new Set(['gh/acme/api#1']) };

      it('keeps Select mode and the checks when nothing changed', () => {
        const same = selectAfterChoose(on, TAB, 'zulu');
        expect(same.on).toBe(true);
        expect([...same.checked]).toEqual(['gh/acme/api#1']);
      });

      it('ends Select mode and clears the checks on another tab', () => {
        const next = selectAfterChoose(on, 'gh/my-prs', 'zulu');
        expect(next).toMatchObject({ on: false, tab: 'gh/my-prs', fleet: 'zulu' });
        expect([...next.checked]).toEqual([]);
      });

      it('ends Select mode and clears the checks on another fleet', () => {
        const next = selectAfterChoose(on, TAB, 'yankee');
        expect(next).toMatchObject({ on: false, tab: TAB, fleet: 'yankee' });
        expect([...next.checked]).toEqual([]);
      });
    });
  });

  describe('the bar', () => {
    it('counts issues, singular for one', () => {
      expect(issuesLabel(1)).toBe('1 issue');
      expect(issuesLabel(2)).toBe('2 issues');
      expect(issuesLabel(50)).toBe('50 issues');
    });

    it('lists the checked orders\' urls in the tab\'s row order, whatever order they were checked in', () => {
      const orders = [issue(3), issue(1), issue(2)];
      const checked = new Set(['gh/acme/api#2', 'gh/acme/api#3']);
      expect(checkedUrls(viewRows(ghOf(orders), TAB, NOW), checked)).toEqual([issueUrl(3), issueUrl(2)]);
    });

    it('lists nothing when nothing is checked', () => {
      expect(checkedUrls(viewRows(ghOf([issue(1)]), TAB, NOW), none)).toEqual([]);
    });
  });

  describe('the newCampaign parameter', () => {
    const refs = (search: string) => newCampaignRefs(search);

    it('round trips full urls, comma-separated into one parameter', () => {
      const urls = [issueUrl(1), issueUrl(2, 'acme/web')];
      expect(refs(newCampaignSearch('', urls))).toEqual(urls);
      expect(new URLSearchParams(newCampaignSearch('', urls)).get('newCampaign')).toBe(urls.join(','));
    });

    it('keeps a GitHub Enterprise host', () => {
      const urls = ['https://ghe.example.com/acme/api/issues/7'];
      expect(refs(newCampaignSearch('', urls))).toEqual(urls);
    });

    it('keeps the other parameters and replaces an earlier newCampaign', () => {
      const search = newCampaignSearch('?order=gh%2Facme%2Fapi%231&newCampaign=old', [issueUrl(4)]);
      const q = new URLSearchParams(search);
      expect(q.get('order')).toBe('gh/acme/api#1');
      expect(q.getAll('newCampaign')).toEqual([issueUrl(4)]);
    });

    it('reads the short owner/repo#n form as a github.com issue url', () => {
      expect(refs('?newCampaign=acme%2Fapi%237,acme%2Fweb%2318')).toEqual([issueUrl(7), issueUrl(18, 'acme/web')]);
    });

    it('drops every ref that is not an issue url or owner/repo#n', () => {
      const bad = ['javascript:alert(1)', 'https://evil.example/x', 'https://github.com/a/b/pull/3', 'https://github.com/a/b/issues/x', 'http://github.com/a/b/issues/3', 'a/b#x'];
      expect(refs(`?newCampaign=${encodeURIComponent([...bad, issueUrl(9)].join(','))}`)).toEqual([issueUrl(9)]);
    });

    it('reads nothing from a search without the parameter or with an empty one', () => {
      expect(refs('')).toEqual([]);
      expect(refs('?order=x')).toEqual([]);
      expect(refs('?newCampaign=')).toEqual([]);
    });

    it('survives a reload: the search built for the url parses to the same refs', () => {
      const urls = [issueUrl(1), 'https://ghe.example.com/acme/api/issues/7'];
      const reloaded = new URL(`http://x/app/orders${newCampaignSearch('?order=k', urls)}`).search;
      expect(refs(reloaded)).toEqual(urls);
    });
  });
});

describe('chain groups in a view tab', () => {
  const B = 'https://github.com/acme/api/pull/41';
  const link = (n: number, position: number, mine = true, size = 3, over: Partial<Order> = {}): Order =>
    order(`acme/api#${n}`, { pr: pr(), author: 'fake-viewer', chain: { id: B, position, size, head: `b${n}`, base: n === 41 ? 'main' : `b${n - 1}`, mine }, ...over });
  const loose = (n: number): Order => order(`acme/api#${n}`, { pr: pr() });
  const mine = [link(41, 1), link(42, 2), link(43, 3)];
  const myPRs = (orders: Order[]) => [gh([view('my-prs', 'My PRs', orders)])];
  const groups = (orders: Order[], ships: Ship[] = [], f = {}) => viewGroups(myPRs(orders), 'gh/my-prs', NOW, ships, f);
  const shape = (g: ReturnType<typeof groups>) => g.map((x) => [x.row.order.id, ...x.children.map((c) => c.order.id)]);

  it('puts chained PRs under one group row, bottom first whatever order the answer gives', () => {
    const g = groups([link(43, 3), link(41, 1), link(42, 2), loose(50)]);
    expect(g.map((x) => x.children.map((c) => c.order.id))).toEqual([['acme/api#41', 'acme/api#42', 'acme/api#43'], []]);
    expect(g[0].row.chainRow).toBe(true);
    expect(g[0].row.stackRow).toBeFalsy();
    expect(g[1].row.order.id).toBe('acme/api#50');
  });

  it('keeps two chains apart by their id', () => {
    const other = (n: number, position: number) => link(n, position, true, 2, { chain: { id: 'https://github.com/acme/api/pull/61', position, size: 2, head: `c${n}`, base: 'main', mine: true } });
    expect(groups([...mine, other(61, 1), other(62, 2)]).map((x) => x.children.length)).toEqual([3, 2]);
  });

  it('says in the stack bar words that the PRs are not a GitHub stack', () => {
    const [g] = groups(mine);
    expect(chainGroupLine(g)).toEqual(stackBarLine({ shape: 'chained', prs: g.children.map((c) => c.order.url!) }));
  });

  it('adds that the chain conflicts with its base as a whole to the group line, shorter on a phone', () => {
    const conflicting = mine.map((o) => ({ ...o, chain: { ...o.chain!, conflicts_with_base: 'main' } }));
    const [g] = groups(conflicting);
    const words = (l: ReturnType<typeof chainGroupLine>) => `${l?.lead}${l?.rest}`;
    expect(words(chainGroupLine(g))).toContain('conflicts with main as a whole');
    expect(words(chainGroupLine(g))).toContain('Not a GitHub stack');
    expect(words(chainGroupLine(g, true))).toContain('main');
    expect(words(chainGroupLine(g, true)).length).toBeLessThan(words(chainGroupLine(g)).length);
    expect(words(chainGroupLine(groups(mine)[0]))).not.toContain('as a whole');
  });

  it('counts the PRs it shows, so a filter that hides one changes the line', () => {
    const named = mine.map((o, i) => ({ ...o, title: i === 2 ? 'other thing' : `fix ${i}` }));
    const [g] = groups(named, [], { query: 'fix' });
    expect(g.children).toHaveLength(2);
    expect(chainGroupLine(g)).toEqual(stackBarLine({ shape: 'chained', prs: g.children.map((c) => c.order.url!) }));
  });

  it('shows the layers above a hidden middle layer as ordinary PRs, since only a run from the bottom can be linked', () => {
    const named = mine.map((o, i) => ({ ...o, title: i === 1 ? 'other thing' : `fix ${i}` }));
    const g = groups(named, [], { query: 'fix' });
    expect(g.map((x) => x.row.chainRow)).toEqual([undefined, undefined]);
    expect(g.map((x) => x.row.order.id)).toEqual(['acme/api#41', 'acme/api#43']);
  });

  it('offers Stack on GitHub only when every PR in the chain is the viewer\'s', () => {
    expect(chainGroupCanStack(groups(mine)[0])).toBe(true);
    const theirs = [link(41, 1, false), link(42, 2, false), link(43, 3, false)];
    const [g] = groups(theirs);
    expect(g.row.chainRow).toBe(true);
    expect(chainGroupLine(g)).not.toBeNull();
    expect(chainGroupCanStack(g)).toBe(false);
  });

  it('launches each layer as a single PR and never launches the group row', () => {
    const [g] = groups(mine);
    expect(g.row.launchable).toBe(false);
    expect(launchRef(g.children[1])).toEqual({ source: 'gh', id: 'acme/api#42', title: 'Title of acme/api#42', text: 'Title of acme/api#42', pr: true });
    expect(shape([g])[0].slice(1)).toEqual(['acme/api#41', 'acme/api#42', 'acme/api#43']);
  });

  it('does not count the group row as a ship carrier, only the layers', () => {
    const [g] = groups(mine, [{ session: 's1', name: 'otter', status: 'moored', url: 'https://github.com/acme/api/pull/42' } as Ship]);
    expect(g.ships).toBe(1);
  });

  it('leaves For you flat', () => {
    const rows = forYou([gh([view('my-prs', 'My PRs', mine.map((o) => ({ ...o, pr: pr({ conflicts: true }) })))])], NOW).needsYou;
    expect(rows.map((r) => r.order.id)).toEqual(['acme/api#41', 'acme/api#42', 'acme/api#43']);
    expect(rows.some((r) => r.chainRow)).toBe(false);
  });
});

describe('the tab Orders opens on', () => {
  const lin = (over: Partial<Source> = {}) => plugin('lin', 'Linear', [view('triage', 'Triage', []), view('mine', 'Mine', [])], over);
  const ghSrc = (over: Partial<Source> = {}) => gh([view('assigned-to-me', 'Assigned to me', []), view('my-prs', 'My PRs', [])], over);
  const open = (srcs: Source[], fromUrl: string | null = null) => openTab(srcs, tabs(srcs), fromUrl);

  it('is For you when no source saved a default', () => {
    expect(open([ghSrc(), lin()])).toBe('for-you');
  });

  it('is the saved default of a GitHub source or a plugin source', () => {
    expect(open([ghSrc({ default_tab: 'my-prs' }), lin()])).toBe('gh/my-prs');
    expect(open([ghSrc(), lin({ default_tab: 'mine' })])).toBe('lin/mine');
    expect(open([lin({ default_tab: 'triage' })])).toBe('lin/triage');
  });

  it('takes GitHub\'s explicit For you over a plugin\'s default', () => {
    expect(open([lin({ default_tab: 'mine' }), ghSrc({ default_tab: 'for-you' })])).toBe('for-you');
  });

  it('falls back to For you when the saved tab is gone', () => {
    expect(open([ghSrc({ default_tab: 'deleted-view' })])).toBe('for-you');
    const hidden = ghSrc({ default_tab: 'my-prs', tabs: [{ id: 'for-you', title: 'For you' }, { id: 'assigned-to-me', title: 'Assigned to me' }] });
    expect(open([hidden])).toBe('for-you');
  });

  it('falls back to the first tab when For you is hidden too', () => {
    const src = ghSrc({ default_tab: 'gone', tabs: [{ id: 'my-prs', title: 'My PRs' }, { id: 'assigned-to-me', title: 'Assigned to me' }] });
    expect(open([src])).toBe('gh/my-prs');
  });

  it('is the URL\'s tab when it names one, whatever the default', () => {
    const srcs = [ghSrc({ default_tab: 'my-prs' }), lin()];
    expect(open(srcs, 'lin/triage')).toBe('lin/triage');
    expect(open(srcs, 'for-you')).toBe('for-you');
    expect(open(srcs, 'lin/nope')).toBe('gh/my-prs');
    expect(defaultTab(srcs, tabs(srcs))).toBe('gh/my-prs');
  });

  it('is saved on the source that owns the tab', () => {
    const srcs = [ghSrc(), lin()];
    expect(defaultTarget(srcs, 'lin/mine')).toEqual({ source: 'lin', tab: 'mine' });
    expect(defaultTarget(srcs, 'gh/my-prs')).toEqual({ source: 'gh', tab: 'my-prs' });
    expect(defaultTarget(srcs, 'for-you')).toEqual({ source: 'gh', tab: 'for-you' });
  });

  it('goes back to For you without a GitHub source by clearing the source that holds the default', () => {
    expect(defaultTarget([lin({ default_tab: 'mine' })], 'for-you')).toEqual({ source: 'lin', tab: '' });
    expect(defaultTarget([lin()], 'for-you')).toBeNull();
  });
});
