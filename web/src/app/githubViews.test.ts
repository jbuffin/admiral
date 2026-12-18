import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { BUILTIN_VIEWS, HOT_LABEL_DEFAULTS, addLabel, checkedWords, editView, forSave, inOrder, intervalLabel, intervalOptions, isRemovable, moveView, needsSignIn, onKey, plainWords, removeLabel, removeView, renameView, setHidden, viewKey, type ViewEntry } from './githubViews';

const goSettings = readFileSync(fileURLToPath(new URL('../../../internal/github/settings.go', import.meta.url)), 'utf8');

describe('the built-in views table', () => {
  it('lists the built-ins the server defaults to, with their ids, titles and searches', () => {
    const block = goSettings.slice(goSettings.indexOf('var defaultViews'));
    const rows = [...block.slice(0, block.indexOf('\n}\n')).matchAll(/ID: "([^"]+)", Title: "([^"]+)"(?:, Query: "([^"]*)")?/g)];
    expect(rows.length).toBe(4);
    expect(BUILTIN_VIEWS.map((v) => [v.id, v.title, v.query ?? ''])).toEqual(rows.map((m) => [m[1], m[2], m[3] ?? '']));
  });

  it('describes For you in the words of the design', () => {
    expect(BUILTIN_VIEWS.find((v) => v.id === 'for-you')?.plain).toBe('Everything below that needs you now: reviews, your PRs with changes requested or failing checks, high-priority issues');
  });
});

describe('a search in plain words', () => {
  it.each([
    ['is:open is:pr author:@me', 'Open PRs you wrote'],
    ['is:open is:pr review-requested:@me draft:false -review:approved', 'Open PRs where you are a requested reviewer, not drafts, not yet approved'],
    ['is:open is:pr review-requested:@me', 'Open PRs where you are a requested reviewer'],
    ['is:open assignee:@me', 'Open issues and PRs assigned to you'],
  ])('says %s as "%s"', (query, words) => {
    expect(plainWords(query)).toBe(words);
  });

  it('shows the search itself when it holds a qualifier it has no words for', () => {
    expect(plainWords('is:open is:pr reviews:approved')).toBe('is:open is:pr reviews:approved');
  });
});

describe('the views list', () => {
  const list = (): ViewEntry[] => [
    { id: 'for-you', builtin: true, hidden: false },
    { id: 'assigned-to-me', builtin: true, hidden: false, title: 'My plate' },
    { id: 'review-requested', builtin: true, hidden: true },
    { id: 'my-prs', builtin: true, hidden: false },
    { id: 'bugs', title: 'Bugs', query: 'is:open label:bug' },
    { id: 'docs', title: 'Docs', query: 'is:open label:docs', hidden: true },
  ];

  it('moves a view from one place to another and keeps the rest in order', () => {
    expect(moveView(list(), 0, 2).map((e) => e.id)).toEqual(['assigned-to-me', 'review-requested', 'for-you', 'my-prs', 'bugs', 'docs']);
    expect(moveView(list(), 5, 0).map((e) => e.id)).toEqual(['docs', 'for-you', 'assigned-to-me', 'review-requested', 'my-prs', 'bugs']);
  });

  it('leaves the list as it was when it moves a view nowhere', () => {
    expect(moveView(list(), 3, 3)).toEqual(list());
  });

  it('hides and shows a view', () => {
    expect(setHidden(list(), 0, true)[0].hidden).toBe(true);
    expect(setHidden(list(), 2, false)[2].hidden).toBe(false);
  });

  it('renames a built-in by setting its title, and clears the title when the name is emptied', () => {
    expect(renameView(list(), 3, 'Mine')[3]).toEqual({ id: 'my-prs', builtin: true, hidden: false, title: 'Mine' });
    const cleared = renameView(list(), 1, '  ')[1];
    expect(cleared).toEqual({ id: 'assigned-to-me', builtin: true, hidden: false });
    expect('title' in cleared).toBe(false);
  });

  it('renames a custom view, and keeps its title when the name is emptied', () => {
    expect(renameView(list(), 4, 'Defects')[4].title).toBe('Defects');
    expect(renameView(list(), 4, '')[4].title).toBe('Bugs');
  });

  it('offers removal for a custom view only', () => {
    expect(list().map(isRemovable)).toEqual([false, false, false, false, true, true]);
  });

  it('removes a custom view', () => {
    expect(removeView(list(), 4).map((e) => e.id)).toEqual(['for-you', 'assigned-to-me', 'review-requested', 'my-prs', 'docs']);
  });

  it('never removes a built-in', () => {
    expect(removeView(list(), 0)).toEqual(list());
  });

  it('does not change the list it was given', () => {
    const before = list();
    const frozen = structuredClone(before);
    moveView(before, 0, 3);
    setHidden(before, 1, true);
    renameView(before, 1, 'x');
    removeView(before, 4);
    expect(before).toEqual(frozen);
  });

  it('saves a custom view with its id but without the marks the server added, and without a search on a built-in', () => {
    const saved = forSave(list());
    expect(saved).toEqual([
      { id: 'for-you', hidden: false },
      { id: 'assigned-to-me', hidden: false, title: 'My plate' },
      { id: 'review-requested', hidden: true },
      { id: 'my-prs', hidden: false },
      { id: 'bugs', title: 'Bugs', query: 'is:open label:bug' },
      { id: 'docs', title: 'Docs', query: 'is:open label:docs', hidden: true },
    ]);
    for (const e of saved.slice(0, 4)) expect('query' in e).toBe(false);
    expect(forSave([{ id: 'mine', fresh: '+new-1', title: 'Mine', query: 'is:open' }])).toEqual([{ id: 'mine', title: 'Mine', query: 'is:open' }]);
    for (const e of saved) expect('builtin' in e).toBe(false);
  });

  it('finds a row by its id, so a change made on it lands after the list moved', () => {
    const moved = moveView(list(), 0, 1);
    expect(viewKey(moved[0], 0)).toBe('assigned-to-me');
    const renamed = onKey(moved, 'for-you', (i) => renameView(moved, i, 'First'));
    expect(renamed.map((e) => e.title)).toEqual(['My plate', 'First', undefined, undefined, 'Bugs', 'Docs']);
    expect(onKey(moved, 'gone', () => [])).toBe(moved);
  });

  it('puts the list in the order of the keys, and keeps an entry no key names at the end', () => {
    expect(inOrder(list(), ['my-prs', 'for-you']).map((e) => e.id)).toEqual(['my-prs', 'for-you', 'assigned-to-me', 'review-requested', 'bugs', 'docs']);
  });

  it('edits a custom view in place: new title and search, the same id, place and hidden', () => {
    const edited = editView(list(), 5, ' Guides ', ' is:open label:guide ');
    expect(edited).toHaveLength(list().length);
    expect(edited[5]).toEqual({ id: 'docs', title: 'Guides', query: 'is:open label:guide', hidden: true });
    expect(forSave(edited)[5]).toEqual({ id: 'docs', title: 'Guides', query: 'is:open label:guide', hidden: true });
    expect(edited.filter((_, i) => i !== 5)).toEqual(list().filter((_, i) => i !== 5));
  });
});

describe('high-priority labels', () => {
  it('start from the defaults the server uses', () => {
    expect(HOT_LABEL_DEFAULTS).toEqual(['priority: high', 'P0', 'P1', 'urgent']);
  });

  it('adds a label to the defaults the first time anything changes', () => {
    expect(addLabel(undefined, 'sev1')).toEqual(['priority: high', 'P0', 'P1', 'urgent', 'sev1']);
  });

  it('removes a label from the defaults the first time anything changes, and writes the whole list', () => {
    expect(removeLabel(undefined, 'P0')).toEqual(['priority: high', 'P1', 'urgent']);
  });

  it('adds to a stored list and trims the label', () => {
    expect(addLabel(['bug'], '  sev1 ')).toEqual(['bug', 'sev1']);
  });

  it('does not add a label that is there already, whatever its case, or an empty one', () => {
    expect(addLabel(['P0', 'urgent'], 'p0')).toEqual(['P0', 'urgent']);
    expect(addLabel(['P0'], '   ')).toEqual(['P0']);
    expect(addLabel(undefined, 'URGENT')).toEqual(['priority: high', 'P0', 'P1', 'urgent']);
  });

  it('removes a stored label whatever its case', () => {
    expect(removeLabel(['P0', 'urgent'], 'URGENT')).toEqual(['P0']);
  });
});

describe('how often to check', () => {
  it('offers 1, 5 and 15 minutes and selects 5 when none is set', () => {
    expect(intervalOptions(undefined)).toEqual({ options: [1, 5, 15], selected: 5 });
  });

  it('selects the stored one of the three', () => {
    expect(intervalOptions(15)).toEqual({ options: [1, 5, 15], selected: 15 });
  });

  it('shows a stored value off the list as a fourth, selected option', () => {
    expect(intervalOptions(7)).toEqual({ options: [1, 5, 15, 7], selected: 7 });
  });

  it('labels an option in minutes', () => {
    expect([1, 5, 15, 7].map(intervalLabel)).toEqual(['1 min', '5 min', '15 min', '7 min']);
  });
});

describe('the dot on the GitHub settings item', () => {
  it.each([['signed_out', true], ['gh_missing', true], ['connected', false], ['checking', false], ['unreachable', false]])('is %s: %s', (state, dot) => {
    expect(needsSignIn({ connection: { state } })).toBe(dot);
  });

  it('is absent with no GitHub source or no connection', () => {
    expect(needsSignIn(undefined)).toBe(false);
    expect(needsSignIn(null)).toBe(false);
    expect(needsSignIn({})).toBe(false);
  });
});

describe('checkedWords', () => {
  const now = Date.parse('2026-01-01T12:00:00Z');
  it('says how long ago the token was checked', () => {
    expect(checkedWords('2026-01-01T11:58:00Z', now)).toBe('2m ago');
    expect(checkedWords('2026-01-01T11:59:59Z', now)).toBe('just now');
    expect(checkedWords(undefined, now)).toBe('');
  });
});

describe('every preset reads in plain words', () => {
  it.each([
    ['is:open is:pr review-requested:@me draft:false -review:approved', 'Open PRs where you are a requested reviewer, not drafts, not yet approved'],
    ['is:open is:pr author:@me draft:false -review:approved', 'Open PRs you wrote, not drafts, not yet approved'],
    ['is:open is:pr author:@me draft:false review:approved', 'Open PRs you wrote, not drafts, approved'],
    ['is:open is:issue assignee:@me', 'Open issues assigned to you'],
    ['is:open mentions:@me', 'Open issues and PRs that mention you'],
    ['is:open involves:@me label:"bug"', 'Open issues and PRs you are involved in, labeled "bug"'],
    ['is:open involves:@me label:"needs design"', 'Open issues and PRs you are involved in, labeled "needs design"'],
    ['is:open author:@me -label:"wip"', 'Open issues and PRs you wrote, not labeled "wip"'],
  ])('says %s as "%s"', (query, words) => {
    expect(plainWords(query)).toBe(words);
  });

  it.each(['is:open is:issue review-requested:@me', 'is:open is:issue author:@me draft:false', 'is:open is:issue author:@me review:approved'])('shows %s as the search, since issues have no reviews', (query) => {
    expect(plainWords(query)).toBe(query);
  });

  it('shows the search itself when a qualifier is not covered, a quoted label included', () => {
    expect(plainWords('is:open label:"needs design" milestone:"v 2"')).toBe('is:open label:"needs design" milestone:"v 2"');
  });
});

describe('a row added this session', () => {
  it('keeps its own key and is saved without it', () => {
    const e: ViewEntry = { title: 'Mine', query: 'is:open', fresh: '+new-1' };
    expect(viewKey(e, 4)).toBe('+new-1');
    expect(forSave([e])).toEqual([{ title: 'Mine', query: 'is:open' }]);
  });
});
