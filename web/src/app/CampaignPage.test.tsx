import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { Fleet, Ship } from "./api";
import type { Campaign, CampaignNode } from "./campaign";
import {
  addOpen,
  CampaignPage,
  CampaignsList,
  CampaignsNav,
} from "./CampaignPage";
import { campaignList, endedOpen } from "./campaignsLink";
import { fleets } from "./fleets";
import { bridgeSearch } from "./peekLink";
import { go } from "./router";
import { loadStation, thisStation } from "./shipAddress";
import { loadStations } from "./stations";
import { resources, ships } from "./shipsLink";
import { SELF, STUDIO, stubStations } from "./testStations";

const rootUrl = "https://github.com/acme/widgets/issues/20";
const childUrl = "https://github.com/acme/widgets/issues/21";
const fleet = {
  key: "zulu",
  name: "Westwind",
  color: "#336699",
  ink: "#fff",
  docks: [{ harness: "claude" }],
} as unknown as Fleet;

const none = { kind: "none", name: "", args: "" } as const;
// The root and the child both disagree with their labels, so a Mode choice and Use labels would show wherever they are offered.
const child: CampaignNode = {
  number: 21,
  title: "Map the parser",
  url: childUrl,
  repo: "acme/widgets",
  status: "ready",
  mode: "with-you",
  skill: none,
  default_mode: "without-you",
  default_skill: none,
  overridden: true,
  labels: ["ready-for-agent"],
};
const root: CampaignNode = {
  number: 20,
  title: "Widgets overhaul",
  url: rootUrl,
  repo: "acme/widgets",
  parent: true,
  status: "ready",
  mode: "with-you",
  skill: none,
  default_mode: "without-you",
  default_skill: none,
  overridden: true,
  labels: ["wayfinder:map"],
  children: [child],
};
const campaign: Campaign = {
  id: "camp-1",
  url: rootUrl,
  fleet: "zulu",
  work_repo: "",
  ended: false,
  last_read: "",
  read_error: "",
  progress: { closed: 0, total: 1 },
  counts: { ready: 1 },
  title: "Widgets overhaul",
  number: 20,
  repo: "https://github.com/acme/widgets",
  followed_at: "",
  ready_with_you: 1,
  ready_without_you: 0,
  reading: false,
  root,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status });
const proj = "/home/jb/proj";

let posts: Record<string, unknown>[];
let follows: Record<string, unknown>[];
let served: Campaign;
let listed: Campaign[] | undefined;
let reorders: unknown[];
let reordered: Campaign[];
let reorderRefusal: string;
beforeEach(() => {
  listed = undefined;
  reorders = [];
  reordered = [];
  reorderRefusal = "";
  posts = [];
  follows = [];
  served = campaign;
  campaignList.value = [];
  endedOpen.value = false;
  fleets.value = [fleet];
  ships.value = [];
  resources.value = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const route = new URL(path, "http://admiral.test").pathname.replace(
        "/api/v1",
        "",
      );
      if (route === "/campaigns/camp-1" && (init.method ?? "GET") === "GET")
        return json(served);
      if (route === "/campaigns" && (init.method ?? "GET") === "GET")
        return json({ campaigns: listed ?? [served] });
      if (route === "/campaigns/order" && init.method === "PUT") {
        reorders.push(JSON.parse(String(init.body)));
        if (reorderRefusal) return json({ error: reorderRefusal }, 500);
        listed = reordered;
        return json({ campaigns: listed });
      }
      if (route === "/campaigns" && init.method === "POST") {
        follows.push(JSON.parse(String(init.body)));
        served = { ...served, ended: false, ended_at: undefined, end_reason: undefined } as Campaign;
        return json(served);
      }
      if (route === "/fleets/zulu/campaigns/search")
        return json({ results: [] });
      if (route === "/launch-orders/dirs")
        return json({
          entries: [
            { path: proj, name: "proj", kind: "checkout", ships_here: 0 },
          ],
          selected: proj,
          clone: null,
        });
      if (route === "/launch-orders/skills")
        return json({
          mark: "/",
          commodore: { found: false, name: "commodore", state: "missing" },
          skills: [],
        });
      if (route === "/launch-orders/crew")
        return json({ members: [], warnings: [], errors: [] });
      if (route === "/campaigns/camp-1/launch" && init.method === "POST") {
        posts.push(JSON.parse(String(init.body)));
        return json({ ship: { session: "zulu-1" } }, 201);
      }
      throw new Error(`unstubbed ${init.method ?? "GET"} ${path}`);
    }),
  );
});
afterEach(() => {
  cleanup();
  addOpen.value = false;
  campaignList.value = [];
  vi.unstubAllGlobals();
});

const opened = async () => {
  render(<CampaignPage id="camp-1" title />);
  return screen.findByRole("button", { name: "Widgets overhaul" });
};

test("tapping the campaign's title opens the root's sheet with what a child's shows, its mode and skill as plain text, and no Mode choice or Use labels", async () => {
  fireEvent.click(await opened());
  const sheet = await screen.findByRole("dialog", { name: "Widgets overhaul" });
  expect(within(sheet).getByText(/acme\/widgets#20 · Ready/)).toBeTruthy();
  expect(within(sheet).getByText("wayfinder:map")).toBeTruthy();
  expect(
    within(sheet)
      .getByRole("link", { name: "Open the issue on GitHub" })
      .getAttribute("href"),
  ).toBe(rootUrl);
  expect(within(sheet).getByText(/With you · Just launch/)).toBeTruthy();
  expect(within(sheet).getByRole("button", { name: "Launch" })).toBeTruthy();
  expect(within(sheet).queryByRole("radiogroup", { name: "Mode" })).toBeNull();
  expect(within(sheet).queryByRole("radio")).toBeNull();
  expect(
    within(sheet).queryByRole("button", { name: "Use labels" }),
  ).toBeNull();
});

test("Launch on the root posts the root's own URL as child_url", async () => {
  fireEvent.click(await opened());
  fireEvent.click(await screen.findByRole("button", { name: "Launch" }));
  await waitFor(() =>
    expect((screen.getByLabelText("Checkout") as HTMLSelectElement).value).toBe(
      proj,
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Launch" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({
    child_url: rootUrl,
    harness: "claude",
    dir: proj,
  });
});

test("a child's sheet still offers the Mode choice and Use labels", async () => {
  render(<CampaignPage id="camp-1" title />);
  fireEvent.click(
    await screen.findByRole("button", { name: /Map the parser/ }),
  );
  const sheet = await screen.findByRole("dialog", { name: /Map the parser/ });
  expect(within(sheet).getByRole("radiogroup", { name: "Mode" })).toBeTruthy();
  expect(
    within(sheet).getByRole("button", { name: "Use labels" }),
  ).toBeTruthy();
});

const nav = async () => {
  go("/app/ships", "?fleet=zulu");
  campaignList.value = [
    { ...campaign, id: "camp-1" },
    { ...campaign, id: "camp-2", title: "Old plan", ended: true },
  ];
  addOpen.value = false;
  render(<CampaignsNav />);
};

test("the sidebar shows one Campaigns row, a link with the Add campaign button beside it, and no second Campaigns label", async () => {
  await nav();
  const links = screen.getAllByRole("link", { name: "Campaigns" });
  expect(links).toHaveLength(1);
  expect(links[0].getAttribute("href")).toBe("/app/campaigns?fleet=zulu");
  expect(screen.getAllByRole("button", { name: "Add campaign" })).toHaveLength(
    1,
  );
  expect(screen.getAllByText("Campaigns")).toHaveLength(1);
  expect(
    links[0].contains(screen.getByRole("button", { name: "Add campaign" })),
  ).toBe(false);
});

test("clicking the Campaigns link opens the Campaigns page", async () => {
  await nav();
  fireEvent.click(screen.getByRole("link", { name: "Campaigns" }));
  expect(location.pathname).toBe("/app/campaigns");
  expect(location.search).toBe("?fleet=zulu");
});

test("clicking + opens the Add campaign modal without leaving the page, and the paste field is gone", async () => {
  await nav();
  expect(screen.queryByRole("dialog", { name: "Add campaign" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Add campaign" }));
  expect(
    await screen.findByRole("dialog", { name: "Add campaign" }),
  ).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "Campaign issue" })).toBeNull();
  expect(location.pathname).toBe("/app/ships");
  expect(location.search).toBe("?fleet=zulu");
});

test("the phone's Campaigns list has an Add campaign button that opens the modal, and no paste field", async () => {
  campaignList.value = [];
  fleets.value = [fleet];
  go("/app/campaigns", "?fleet=zulu");
  render(<CampaignsList phone title />);
  expect(screen.queryByRole("textbox", { name: "Campaign issue" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Add campaign" }));
  expect(
    await screen.findByRole("dialog", { name: "Add campaign" }),
  ).toBeTruthy();
  expect(location.pathname).toBe("/app/campaigns");
});

test("an empty Following list points to Add campaign", () => {
  render(<CampaignsList phone={false} title />);
  expect(screen.getByText(/Add campaign/)).toBeTruthy();
  expect(screen.queryByText(/pasting/)).toBeNull();
});

test("the followed campaigns and Ended (n) still show under the row", async () => {
  await nav();
  expect(screen.getByRole("link", { name: /Widgets overhaul/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Ended (1)" })).toBeTruthy();
});

const summary: Campaign = {
  ...campaign,
  repo: "https://github.com/acme/widgets",
  progress: { closed: 0, total: 1 },
  counts: { ready: 2, underway: 3 },
  ready_with_you: 2,
};
const summaryOf = (over: Partial<Campaign>) => ({ ...summary, ...over });

test("the sidebar row names the repo and issue, never Map, and says what its badge counts", () => {
  campaignList.value = [summary];
  render(<CampaignsNav />);
  const row = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(within(row).getByText("acme/widgets#20 · 0 of 1")).toBeTruthy();
  expect(row.textContent).not.toContain("Map");
  expect(screen.getByRole("link", { name: /2 ready, with you/ })).toBeTruthy();
});

test("a list card shows the same meta line and the same ready count as the sidebar row", () => {
  campaignList.value = [summary];
  render(<CampaignsNav />);
  const row = screen.getByRole("link", { name: /Widgets overhaul/ });
  const rowMeta = within(row).getByText(/acme\/widgets#20/).textContent;
  expect(row.getAttribute("href")).toBeTruthy();
  expect(screen.getByRole("link", { name: /2 ready, with you/ })).toBe(row);
  cleanup();
  render(<CampaignsList phone={false} title />);
  const card = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(within(card).getByText("acme/widgets#20 · 0 of 1").textContent).toBe(
    rowMeta,
  );
  expect(card.textContent).not.toContain("Map");
  expect(screen.getByRole("link", { name: /2 ready, with you/ })).toBe(card);
});

test("a list card shows its underway count with what it counts", () => {
  campaignList.value = [summary];
  render(<CampaignsList phone={false} title />);
  const card = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(screen.getByRole("link", { name: /3 underway/ })).toBe(card);
});

test("a list card shows neither count when both are 0 or absent", () => {
  campaignList.value = [
    summaryOf({ ready_with_you: 0, counts: { ready: 0, underway: 0 } }),
    summaryOf({
      id: "camp-2",
      title: "Gadgets",
      ready_with_you: 0,
      counts: {},
    }),
  ];
  render(<CampaignsList phone={false} title />);
  for (const name of [/Widgets overhaul/, /Gadgets/]) {
    const card = screen.getByRole("link", { name });
    expect(card.textContent).not.toMatch(/ready, with you|underway/);
  }
});

test("the Ended tab's cards carry the same counts", () => {
  campaignList.value = [summaryOf({ ended: true })];
  endedOpen.value = true;
  render(<CampaignsList phone={false} title />);
  const card = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(card.getAttribute("href")).toBeTruthy();
  expect(
    screen.getByRole("link", { name: /2 ready, with you 3 underway/ }),
  ).toBe(card);
});

test("on a campaign's page Done shows its count with its rows hidden, and tapping its head shows them", async () => {
  const shipped: CampaignNode = {
    ...child,
    number: 22,
    title: "Shipped the lexer",
    url: "https://github.com/acme/widgets/issues/22",
    status: "done",
  };
  served = {
    ...campaign,
    progress: { closed: 1, total: 2 },
    root: { ...root, children: [child, shipped] },
  };
  render(<CampaignPage id="camp-1" title />);
  expect(
    await screen.findByRole("button", { name: /Map the parser/ }),
  ).toBeTruthy();
  const head = screen.getByRole("heading", { name: /^Done/ });
  expect(within(head).getByText("1")).toBeTruthy();
  expect(screen.queryByText("Shipped the lexer")).toBeNull();
  const toggle = within(head).getByRole("button");
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("Shipped the lexer")).toBeTruthy();
  expect(
    screen
      .getByRole("heading", { name: /^Ready, with you/ })
      .querySelector("button"),
  ).toBeNull();
});

const unfollowed = () =>
  ({ ...campaign, ended: true, ended_at: "2026-01-01T12:00:00Z", end_reason: "unfollowed" }) as Campaign;
const treeClosed = () =>
  ({ ...campaign, ended: true, ended_at: "2026-01-01T12:00:00Z", end_reason: "ended" }) as Campaign;

test("an unfollowed campaign offers Follow again and no Unfollow, and following again returns it to the sidebar", async () => {
  go("/app/ships", "?fleet=zulu");
  served = unfollowed();
  campaignList.value = [served];
  render(
    <>
      <CampaignsNav />
      <CampaignPage id="camp-1" title />
    </>,
  );
  const again = await screen.findByRole("button", { name: "Follow again" });
  expect(screen.queryByRole("button", { name: "Unfollow" })).toBeNull();
  expect(screen.queryByRole("link", { name: /Widgets overhaul/ })).toBeNull();

  fireEvent.click(again);

  await waitFor(() => expect(follows).toHaveLength(1));
  expect(follows[0]).toMatchObject({ reference: rootUrl });
  expect(await screen.findByRole("link", { name: /Widgets overhaul/ })).toBeTruthy();
  expect(await screen.findByRole("button", { name: "Unfollow" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Follow again" })).toBeNull();
});

test("a campaign that ended because its tree closed shows Ended and no Follow again", async () => {
  served = treeClosed();
  render(<CampaignPage id="camp-1" title />);
  await screen.findByRole("button", { name: "Widgets overhaul" });
  await waitFor(() => expect(screen.getByText("Ended")).toBeTruthy());
  expect(screen.queryByRole("button", { name: "Follow again" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Unfollow" })).toBeNull();
});

const drafter = (over: Record<string, unknown> = {}) =>
  ({
    session: "saltpaw",
    name: "Saltpaw",
    title: "Plan the parser rewrite",
    fleet: "zulu",
    harness: "claude",
    status: "underway",
    skill: "wayfinder",
    skill_kind: "skill",
    drafting: true,
    crew: [],
    ...over,
  }) as unknown as Ship;
const draftingRow = () =>
  Array.from(document.querySelectorAll("a, button")).find((el) =>
    /Drafting a campaign/.test(el.textContent ?? ""),
  ) as HTMLElement | undefined;
const draftingRows = () =>
  Array.from(document.querySelectorAll("a, button")).filter((el) =>
    /Drafting a campaign/.test(el.textContent ?? ""),
  );

test("the sidebar shows a Drafting row for a drafting ship of the fleet, with its skill and ship name, above the followed campaigns", async () => {
  ships.value = [drafter()];
  await nav();
  const row = draftingRow()!;
  expect(row.textContent).toMatch(
    /^\s*Drafting a campaign\s*·\s*\/wayfinder\s*·\s*Saltpaw\s*$/,
  );
  expect(row.textContent).not.toContain("Plan the parser rewrite");
  const followed = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(
    row.compareDocumentPosition(followed) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

test("the Drafting row shows a ship's name and skill as text, never as markup", async () => {
  ships.value = [drafter({ name: "<b>Salt</b> *paw*", skill: "<i>way</i>_*x*" })];
  await nav();
  const row = draftingRow()!;
  expect(row.textContent).toContain("<b>Salt</b> *paw*");
  expect(row.textContent).toContain("/<i>way</i>_*x*");
  expect(row.querySelector("b, i, em")).toBeNull();
});

test("a drafting ship of another fleet, and a ship that is not drafting, show no Drafting row", async () => {
  ships.value = [
    drafter({ session: "other", fleet: "alpha" }),
    drafter({ session: "plain", drafting: undefined }),
  ];
  await nav();
  expect(draftingRows()).toHaveLength(0);
});

test("the Drafting row goes when the ship drops drafting, and the followed campaign shows, with no reload", async () => {
  ships.value = [drafter()];
  campaignList.value = [];
  go("/app/ships", "?fleet=zulu");
  render(<CampaignsNav />);
  expect(draftingRow()).toBeTruthy();
  expect(screen.queryByRole("link", { name: /Widgets overhaul/ })).toBeNull();
  ships.value = [drafter({ drafting: undefined })];
  campaignList.value = [{ ...campaign, id: "camp-1" }];
  await waitFor(() => expect(draftingRow()).toBeUndefined());
  expect(screen.getByRole("link", { name: /Widgets overhaul/ })).toBeTruthy();
});

test("the Drafting row goes when the ship is gone", async () => {
  ships.value = [drafter()];
  await nav();
  expect(draftingRow()).toBeTruthy();
  ships.value = [];
  await waitFor(() => expect(draftingRow()).toBeUndefined());
});

test("tapping the Drafting row opens the ship's bridge", async () => {
  ships.value = [drafter()];
  await nav();
  fireEvent.click(draftingRow()!);
  expect(location.pathname).toBe("/app/ships/saltpaw");
});

test("a moored drafting ship keeps its Drafting row", async () => {
  ships.value = [drafter({ status: "moored" })];
  await nav();
  expect(draftingRows()).toHaveLength(1);
});

test("the phone's Campaigns list shows the Drafting row above the cards and drops the empty line while one shows", () => {
  ships.value = [drafter()];
  campaignList.value = [];
  go("/app/campaigns", "?fleet=zulu");
  render(<CampaignsList phone title />);
  expect(draftingRows()).toHaveLength(1);
  expect(screen.queryByText(/Follow a campaign with Add campaign/)).toBeNull();
  cleanup();
  campaignList.value = [{ ...campaign, id: "camp-1" }];
  render(<CampaignsList phone title />);
  const row = draftingRow()!;
  const card = screen.getByRole("link", { name: /Widgets overhaul/ });
  expect(
    row.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

describe("Drafting rows on a station with a link", () => {
  const ZULU = { key: "zulu", name: "Westwind", color: "#336699", ink: "#ffffff" };
  const YANKEE = { key: "yankee", name: "Yard", color: "#663399", ink: "#ffffff" };

  beforeEach(async () => {
    stubStations({ [STUDIO]: { name: "Studio", fleets: [ZULU, YANKEE] } });
    await loadStation();
    await loadStations();
  });
  afterEach(async () => {
    cleanup();
    stubStations({});
    await loadStations();
    thisStation.value = "";
    go("/app/campaigns", "");
  });

  const saltpaw = () => drafter({ station: SELF });
  const heron = () => drafter({ station: STUDIO, session: "heron", name: "Heron" });
  // Tern runs on the other station and was launched from here; Wren the other way round.
  const tern = () => drafter({ station: STUDIO, session: "tern", name: "Tern", fleet: "yankee", launching_station: SELF, launching_fleet: "zulu" });
  const wren = () => drafter({ station: SELF, session: "wren", name: "Wren", launching_station: STUDIO, launching_fleet: "yankee" });
  const shown = () => draftingRows().map((r) => ["Saltpaw", "Heron", "Tern", "Wren"].find((n) => r.textContent!.includes(n))).sort();

  test.each([
    ["this station's fleet", "zulu", ["Saltpaw", "Tern", "Wren"]],
    ["the other station's fleet of the same key", `${STUDIO}:zulu`, ["Heron"]],
    ["the other station's fleet on each crossed ship's far side", `${STUDIO}:yankee`, ["Tern", "Wren"]],
  ])("%s lists the ships its Ships list would", (_, ref, names) => {
    ships.value = [saltpaw(), heron(), tern(), wren()];
    campaignList.value = [];
    go("/app/ships", `?fleet=${ref}`);
    render(<CampaignsNav />);
    expect(shown()).toEqual(names);
  });

  test("the phone's empty line goes by the rows it shows", () => {
    campaignList.value = [];
    go("/app/campaigns", "?fleet=zulu");
    ships.value = [heron()];
    render(<CampaignsList phone title />);
    expect(shown()).toEqual([]);
    expect(screen.getByText(/Follow a campaign with Add campaign/)).toBeTruthy();
    cleanup();
    ships.value = [tern()];
    render(<CampaignsList phone title />);
    expect(shown()).toEqual(["Tern"]);
    expect(screen.queryByText(/Follow a campaign with Add campaign/)).toBeNull();
  });
});

const working = { id: "cm-1", ts: "2026-01-01T11:00:00Z", launched: 2, waiting_children: 1 };

test("a campaign with an open work commitment says AdmiralBot is working on it, with its counts, and not that Admiral is only following", async () => {
  served = { ...campaign, commitment: working };
  render(<CampaignPage id="camp-1" title />);
  expect(await screen.findByText(/AdmiralBot is working on this campaign/)).toBeTruthy();
  expect(screen.getByText(/2 launched/)).toBeTruthy();
  expect(screen.getByText(/1 waiting/)).toBeTruthy();
  expect(screen.queryByText(/only following/i)).toBeNull();
  expect(screen.queryByText(/Admiral is working/)).toBeNull();
});

test("a working campaign with no children launched yet shows the line and no zero counts", async () => {
  served = { ...campaign, commitment: { id: "cm-1", ts: "2026-01-01T11:00:00Z" } };
  render(<CampaignPage id="camp-1" title />);
  expect(await screen.findByText(/AdmiralBot is working on this campaign/)).toBeTruthy();
  expect(screen.queryByText(/launched/)).toBeNull();
  expect(screen.queryByText(/0 waiting/)).toBeNull();
});

test("a followed campaign with no commitment says Admiral is only following it and how to start the work with its own ref", async () => {
  render(<CampaignPage id="camp-1" title />);
  expect(await screen.findByText(/only following/i)).toBeTruthy();
  expect(screen.getByText(/"work on acme\/widgets#20"/)).toBeTruthy();
  expect(screen.queryByText(/AdmiralBot is working on this campaign/)).toBeNull();
});

test("the following-only hint names the issue URL when the campaign is not on github.com", async () => {
  served = {
    ...campaign,
    url: "https://ghe.example.com/acme/widgets/issues/20",
    repo: "https://ghe.example.com/acme/widgets",
  };
  render(<CampaignPage id="camp-1" title />);
  expect(await screen.findByText(/"work on https:\/\/ghe\.example\.com\/acme\/widgets\/issues\/20"/)).toBeTruthy();
});

test("an ended campaign with no commitment shows neither the working line nor the following-only hint", async () => {
  served = treeClosed();
  render(<CampaignPage id="camp-1" title />);
  await waitFor(() => expect(screen.getByText("Ended")).toBeTruthy());
  expect(screen.queryByText(/only following/i)).toBeNull();
  expect(screen.queryByText(/work on acme\/widgets#20/)).toBeNull();
  expect(screen.queryByText(/AdmiralBot is working on this campaign/)).toBeNull();
});

test("an ended campaign whose commitment is still open shows the working line", async () => {
  served = { ...treeClosed(), commitment: working };
  render(<CampaignPage id="camp-1" title />);
  expect(await screen.findByText(/AdmiralBot is working on this campaign/)).toBeTruthy();
  expect(screen.queryByText(/only following/i)).toBeNull();
});

const crewShip = (over: Record<string, unknown> = {}) =>
  ({
    session: "saltpaw",
    name: "Saltpaw",
    title: "Map the parser",
    fleet: "zulu",
    harness: "claude",
    status: "underway",
    source: "campaign",
    url: childUrl,
    crew: [],
    ...over,
  }) as unknown as Ship;
const serveChild = (over: Partial<CampaignNode>, campaignOver: Partial<Campaign> = {}) => {
  const kid = { ...child, ...over } as CampaignNode;
  served = { ...campaign, ...campaignOver, root: { ...root, children: [kid] } } as Campaign;
};
const childSheet = async () => {
  render(<CampaignPage id="camp-1" title />);
  fireEvent.click(await screen.findByRole("button", { name: /Map the parser/ }));
  return screen.findByRole("dialog", { name: /Map the parser/ });
};

test("an underway child with a ship in the list opens a dialog whose primary button is Open bridge, and it goes to that ship's bridge", async () => {
  serveChild({ status: "underway", ship: "Someone Else" });
  ships.value = [crewShip()];
  const sheet = await childSheet();
  const link = within(sheet).getByRole("link", { name: "Open bridge" });
  expect(link.classList.contains("primary")).toBe(true);
  expect(link.getAttribute("href")).toBe("/app/ships/saltpaw" + bridgeSearch("zulu"));
  fireEvent.click(link);
  expect(location.pathname).toBe("/app/ships/saltpaw");
});

test("Launch another ship opens the launch form and its launch posts anyway: true", async () => {
  serveChild({ status: "underway", ship: "Saltpaw" });
  ships.value = [crewShip()];
  const sheet = await childSheet();
  fireEvent.click(within(sheet).getByRole("button", { name: "Launch another ship" }));
  await waitFor(() =>
    expect((screen.getByLabelText("Checkout") as HTMLSelectElement).value).toBe(proj),
  );
  fireEvent.click(screen.getByRole("button", { name: "Launch" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ child_url: childUrl, harness: "claude", dir: proj, anyway: true });
});

test("a ready child's dialog keeps Close and Launch, with no Open bridge and no Launch another ship", async () => {
  ships.value = [crewShip()];
  const sheet = await childSheet();
  expect(within(sheet).getByRole("button", { name: "Close" })).toBeTruthy();
  expect(within(sheet).getByRole("button", { name: "Launch" })).toBeTruthy();
  expect(within(sheet).queryByRole("link", { name: "Open bridge" })).toBeNull();
  expect(within(sheet).queryByRole("button", { name: "Launch another ship" })).toBeNull();
});

test("an underway child whose ship is moored still shows Open bridge", async () => {
  serveChild({ status: "underway", ship: "Saltpaw" });
  ships.value = [crewShip({ status: "moored" })];
  const sheet = await childSheet();
  expect(within(sheet).getByRole("link", { name: "Open bridge" })).toBeTruthy();
});

test("an underway child held by a ship that is not a campaign ship shows Open bridge to that ship's bridge, found by the child's ship name", async () => {
  serveChild({ status: "underway", ship: "Saltpaw" });
  ships.value = [crewShip({ session: "orders-1", source: "orders", url: undefined, issues: undefined })];
  const sheet = await childSheet();
  fireEvent.click(within(sheet).getByRole("link", { name: "Open bridge" }));
  expect(location.pathname).toBe("/app/ships/orders-1");
});

test("an underway child held by a nameless ship shows Open bridge to it, found by the child's ship session", async () => {
  serveChild({ status: "underway", ship: "orders-1" });
  ships.value = [crewShip({ session: "orders-1", name: "", source: "orders", url: undefined, issues: undefined })];
  const sheet = await childSheet();
  fireEvent.click(within(sheet).getByRole("link", { name: "Open bridge" }));
  expect(location.pathname).toBe("/app/ships/orders-1");
});

test("a child held on another station names the station and links no ship, even a local one of the same name", async () => {
  serveChild({ status: "underway", ship: "Saltpaw", ship_station: "Studio <b>Mac</b>" });
  ships.value = [crewShip()];
  const sheet = await childSheet();
  expect(screen.getByText("Underway · Saltpaw on Studio <b>Mac</b>")).toBeTruthy();
  expect(sheet.textContent).toContain("Underway · Saltpaw on Studio <b>Mac</b>");
  expect(within(sheet).queryByRole("link", { name: "Open bridge" })).toBeNull();
});

test("an underway child whose ship is not in the ship list shows no Open bridge", async () => {
  serveChild({ status: "underway", ship: "Saltpaw" });
  ships.value = [];
  const sheet = await childSheet();
  expect(within(sheet).queryByRole("link", { name: "Open bridge" })).toBeNull();
});

test("on an ended campaign an underway child with a ship shows Open bridge and no Launch another ship", async () => {
  serveChild({ status: "underway", ship: "Saltpaw" }, { ended: true, end_reason: "ended" });
  ships.value = [crewShip()];
  const sheet = await childSheet();
  expect(within(sheet).getByRole("link", { name: "Open bridge" })).toBeTruthy();
  expect(within(sheet).queryByRole("button", { name: "Launch another ship" })).toBeNull();
});

test.each([
  ["underway", "Underway"],
  ["lost", "Lost"],
] as const)("a child the server calls underway whose ship is %s reads %s", async (status, word) => {
  serveChild({ status: "underway", ship: "Saltpaw", ship_lost: status === "lost" });
  ships.value = [crewShip({ status })];
  const sheet = await childSheet();
  expect(sheet.textContent).toContain(`${word} · Saltpaw`);
  expect(screen.getByRole("button", { name: new RegExp(`${word} · Saltpaw`) })).toBeTruthy();
  if (status === "lost") expect(sheet.textContent).not.toContain("Underway");
});

const peerHeld: Partial<CampaignNode> = { status: "underway", ship: "Saltpaw", ship_station: "Studio" };

test("a child another station's ship holds offers Launch another ship and no Open bridge, and its launch posts anyway: true", async () => {
  serveChild(peerHeld);
  ships.value = [crewShip()];
  const sheet = await childSheet();
  expect(within(sheet).queryByRole("link", { name: "Open bridge" })).toBeNull();
  expect(within(sheet).queryByRole("button", { name: "Launch" })).toBeNull();
  fireEvent.click(within(sheet).getByRole("button", { name: "Launch another ship" }));
  await waitFor(() =>
    expect((screen.getByLabelText("Checkout") as HTMLSelectElement).value).toBe(proj),
  );
  fireEvent.click(screen.getByRole("button", { name: "Launch" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0]).toMatchObject({ child_url: childUrl, harness: "claude", dir: proj, anyway: true });
});

test("a child another station's ship holds offers Launch another ship only while the campaign is open", async () => {
  serveChild(peerHeld);
  const open = await childSheet();
  expect(within(open).getByRole("button", { name: "Launch another ship" })).toBeTruthy();

  cleanup();
  serveChild(peerHeld, { ended: true, end_reason: "ended" });
  const ended = await childSheet();
  expect(within(ended).queryByRole("button", { name: "Launch another ship" })).toBeNull();
});

const three = (): Campaign[] => [
  { ...campaign, id: "camp-1", title: "Alpha plan" },
  { ...campaign, id: "camp-2", title: "Bravo plan" },
  { ...campaign, id: "camp-9", title: "Old plan", ended: true },
  { ...campaign, id: "camp-8", title: "Other fleet plan", fleet: "alpha" },
  { ...campaign, id: "camp-3", title: "Charlie plan" },
];
// The server's stored list after a reorder: only the sent campaigns' slots are refilled.
const stored = (...ids: string[]) =>
  ids.map((id) => three().find((c) => c.id === id)!);
const cardsPage = () => {
  go("/app/campaigns", "?fleet=zulu");
  listed = three();
  campaignList.value = listed;
  render(<CampaignsList phone={false} title />);
};
const card = (title: string) =>
  screen.getByRole("link", { name: new RegExp(title) });
const shownOrder = () =>
  screen
    .getAllByRole("link", { name: /plan/ })
    .map((l) => l.textContent!.match(/(\w+) plan/)![1]);

test("a card in the Following list has no drag handle: its link is the only interactive thing in its list item", () => {
  cardsPage();
  for (const item of screen.getAllByRole("listitem")) {
    expect(within(item).getAllByRole("link")).toHaveLength(1);
    expect(within(item).queryByRole("button")).toBeNull();
    expect(
      item.querySelectorAll("a, button, input, select, textarea, [tabindex]"),
    ).toHaveLength(1);
    for (const el of item.querySelectorAll("[aria-label], [title]"))
      expect(
        `${el.getAttribute("aria-label")} ${el.getAttribute("title")}`,
      ).not.toMatch(/\b(grip|handle|drag|move)\b/i);
    expect(item.textContent).not.toMatch(/\b(grip|handle|drag|move)\b/i);
  }
});

test("clicking a card opens that campaign and sends no reorder", () => {
  cardsPage();
  fireEvent.click(card("Bravo plan"));
  expect(location.pathname).toBe("/app/campaigns/camp-2");
  expect(reorders).toEqual([]);
});

test("Alt+ArrowUp on a focused card moves it up one place, keeps focus on it and saves the Following cards' ids", async () => {
  cardsPage();
  reordered = stored("camp-1", "camp-3", "camp-9", "camp-8", "camp-2");
  card("Charlie plan").focus();
  fireEvent.keyDown(card("Charlie plan"), { key: "ArrowUp", altKey: true });
  await waitFor(() =>
    expect(shownOrder()).toEqual(["Alpha", "Charlie", "Bravo"]),
  );
  await waitFor(() => expect(reorders).toHaveLength(1));
  expect(reorders[0]).toEqual({ ids: ["camp-1", "camp-3", "camp-2"] });
  expect(shownOrder()).toEqual(["Alpha", "Charlie", "Bravo"]);
  expect(document.activeElement).toBe(card("Charlie plan"));
});

test("Alt+ArrowDown on a focused card moves it down one place and saves", async () => {
  cardsPage();
  reordered = stored("camp-2", "camp-1", "camp-9", "camp-8", "camp-3");
  card("Alpha plan").focus();
  fireEvent.keyDown(card("Alpha plan"), { key: "ArrowDown", altKey: true });
  await waitFor(() =>
    expect(shownOrder()).toEqual(["Bravo", "Alpha", "Charlie"]),
  );
  await waitFor(() => expect(reorders).toHaveLength(1));
  expect(reorders[0]).toEqual({ ids: ["camp-2", "camp-1", "camp-3"] });
  expect(shownOrder()).toEqual(["Bravo", "Alpha", "Charlie"]);
  expect(document.activeElement).toBe(card("Alpha plan"));
});

test("a reorder the server refuses puts its list order back and shows the refusal", async () => {
  cardsPage();
  reorderRefusal = "could not save campaigns.json";
  card("Bravo plan").focus();
  fireEvent.keyDown(card("Bravo plan"), { key: "ArrowUp", altKey: true });
  expect((await screen.findByRole("alert")).textContent).toContain(
    "could not save campaigns.json",
  );
  await waitFor(() =>
    expect(shownOrder()).toEqual(["Alpha", "Bravo", "Charlie"]),
  );
  expect(reorders).toHaveLength(1);
});

const pointer = { pointerId: 7, isPrimary: true, button: 0, clientX: 10, clientY: 10 };

test("after a drag that got no click of its own, a click on an ended campaign still opens it", () => {
  cardsPage();
  const mouse = { ...pointer, pointerType: "mouse" };
  fireEvent.pointerDown(card("Bravo plan"), mouse);
  fireEvent.pointerMove(card("Bravo plan"), { ...mouse, clientY: 15 });
  fireEvent.pointerUp(card("Bravo plan"), { ...mouse, clientY: 15 });
  fireEvent.click(screen.getByRole("button", { name: "Ended (1)" }));
  // detail 1 is a real click; 0 would read as a keyboard activation.
  fireEvent.click(card("Old plan"), { detail: 1 });
  expect(location.pathname).toBe("/app/campaigns/camp-9");
});

test("a finger that moves before the hold time lifts no card and sends no reorder", () => {
  vi.useFakeTimers();
  try {
    cardsPage();
    const touch = { ...pointer, pointerType: "touch" };
    fireEvent.pointerDown(card("Bravo plan"), touch);
    fireEvent.pointerMove(card("Bravo plan"), { ...touch, clientY: 30 });
    act(() => void vi.advanceTimersByTime(400));
    expect(document.querySelector("[data-lifted]")).toBeNull();
    fireEvent.pointerUp(card("Bravo plan"), { ...touch, clientY: 30 });
    expect(reorders).toEqual([]);
  } finally {
    vi.useRealTimers();
  }
});

afterEach(() => document.querySelector('meta[name="admiral-merge-token"]')?.remove());

const mergeSwitch = () => screen.queryByRole('switch', { name: /auto-merge/i });

// Serves the campaign, and answers the switch's PUT as the server would: refused with `refusal`, else stored.
function stubSwitch(refusal = '') {
  const sent: { method: string; path: string; body: unknown; token: string | null }[] = [];
  const base = globalThis.fetch;
  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    if (init.method !== 'PUT') return base(path, init);
    const body = JSON.parse(String(init.body)) as { on: boolean };
    sent.push({ method: 'PUT', path, body, token: new Headers(init.headers).get('X-Admiral-Merge-Token') });
    if (refusal) return json({ error: refusal }, 500);
    served = { ...served, commitment: { ...served.commitment!, auto_merge: body.on } };
    return json({ auto_merge: body.on });
  });
  return sent;
}

test('a worked campaign has an Auto-merge switch that is off until turned on, and turning it on sends the merge token', async () => {
  const meta = document.createElement('meta');
  meta.name = 'admiral-merge-token';
  meta.content = 'fake-token-merge';
  document.head.append(meta);
  served = { ...campaign, commitment: working };
  const sent = stubSwitch();
  render(<CampaignPage id='camp-1' title />);
  const toggle = await screen.findByRole('switch', { name: /auto-merge/i });
  expect(toggle.getAttribute('aria-checked')).toBe('false');

  fireEvent.click(toggle);

  await waitFor(() => expect(mergeSwitch()!.getAttribute('aria-checked')).toBe('true'));
  expect(sent).toHaveLength(1);
  expect(sent[0].path).toBe('/api/v1/chat/zulu/commitments/cm-1/auto-merge');
  expect(sent[0].body).toEqual({ on: true });
  expect(sent[0].token).toBe('fake-token-merge');
});

test('the Auto-merge switch shows a campaign with auto-merge as on, and turns it off', async () => {
  served = { ...campaign, commitment: { ...working, auto_merge: true } };
  const sent = stubSwitch();
  render(<CampaignPage id='camp-1' title />);
  const toggle = await screen.findByRole('switch', { name: /auto-merge/i });
  expect(toggle.getAttribute('aria-checked')).toBe('true');

  fireEvent.click(toggle);

  await waitFor(() => expect(mergeSwitch()!.getAttribute('aria-checked')).toBe('false'));
  expect(sent.map((r) => r.body)).toEqual([{ on: false }]);
});

test('the Auto-merge switch shows what the server answers, not what was asked', async () => {
  served = { ...campaign, commitment: working };
  const sent: unknown[] = [];
  const base = globalThis.fetch;
  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    if (init.method !== 'PUT') return base(path, init);
    sent.push(JSON.parse(String(init.body)));
    return json({ auto_merge: false });
  });
  render(<CampaignPage id='camp-1' title />);
  fireEvent.click(await screen.findByRole('switch', { name: /auto-merge/i }));

  // a click lands only once the first answer is applied
  await waitFor(() => {
    fireEvent.click(mergeSwitch()!);
    expect(sent.length).toBeGreaterThan(1);
  });
  expect(sent[1]).toEqual({ on: true });
  expect(mergeSwitch()!.getAttribute('aria-checked')).toBe('false');
});

test('a refused Auto-merge change says why and leaves the switch off', async () => {
  served = { ...campaign, commitment: working };
  stubSwitch('the ledger could not be written');
  render(<CampaignPage id='camp-1' title />);

  fireEvent.click(await screen.findByRole('switch', { name: /auto-merge/i }));

  expect((await screen.findByRole('alert')).textContent).toMatch(/the ledger could not be written/);
  expect(mergeSwitch()!.getAttribute('aria-checked')).toBe('false');
});

test('an Auto-merge change refused for an old merge token says to reload', async () => {
  served = { ...campaign, commitment: working };
  const base = globalThis.fetch;
  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => (init.method === 'PUT' ? new Response(JSON.stringify({ error: 'bad merge token' }), { status: 403 }) : base(path, init)));
  render(<CampaignPage id='camp-1' title />);

  fireEvent.click(await screen.findByRole('switch', { name: /auto-merge/i }));

  expect((await screen.findByRole('alert')).textContent).toContain('Admiral restarted, reload to change auto-merge');
  expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy();
});

test('a campaign nobody works on has only the local Auto-merge switch for the message', async () => {
  served = { ...campaign, commitment: working };
  render(<CampaignPage id='camp-1' title />);
  expect(await screen.findByRole('switch', { name: /auto-merge/i })).toBeTruthy();
  cleanup();

  served = campaign;
  await opened();
  expect(mergeSwitch()!.getAttribute('aria-checked')).toBe('false');
  expect(screen.getAllByRole('switch', { name: /auto-merge/i })).toHaveLength(1);
});

// "Tell AdmiralBot to work on this": the campaign page sends the chat message an engineer would type.
const COVE = "f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6";
const tellLabel = "Tell AdmiralBot to work on this";
const notReady = /AdmiralBot's chat isn't ready yet\. Open the chat to set it up\./;
const chatUp = { fleet: "zulu", running: true, state: "idle", messages: [], questions: [] };

type Call = { method: string; path: string; body: unknown };
let calls: Call[];
let chat: Record<string, unknown>;
let sendReply: () => Response;
let sends: () => Call[];

// Answers the chat routes of fleet zulu, on this station or behind a station's relay prefix, and the campaign reads under the same prefix.
function stubChat() {
  const base = globalThis.fetch;
  calls = [];
  chat = chatUp;
  sendReply = () => json({}, 200);
  sends = () => calls.filter((c) => c.method === "POST" && c.path.endsWith("/chat/zulu/messages"));
  vi.stubGlobal("fetch", async (path: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const url = new URL(path, "http://admiral.test").pathname;
    if (url.includes("/chat/zulu/")) {
      calls.push({ method, path: url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith("/session")) return json(chat);
      if (url.endsWith("/messages")) return sendReply();
      return json({}, 200);
    }
    const unprefixed = path.replace(/\/stations\/[0-9a-f]{32}/, "");
    if (/\/campaigns\/camp-1$/.test(url) && method === "GET") calls.push({ method, path: url, body: undefined });
    return base(unprefixed, init);
  });
}

const tellButton = () => screen.queryByRole("button", { name: tellLabel });
const chatLinks = () => screen.queryAllByRole("link", { name: "Open the chat" });
const reads = () => calls.filter((c) => c.method === "GET" && /\/campaigns\/camp-1$/.test(c.path));
const starts = () => calls.filter((c) => c.path.endsWith("/chat/zulu/start"));

const tell = async () => {
  fireEvent.click(await screen.findByRole("button", { name: tellLabel }));
  const sheet = await screen.findByRole("dialog", { name: tellLabel });
  fireEvent.click(within(sheet).getByRole("button", { name: tellLabel }));
  return sheet;
};

test("a campaign nobody works shows the Tell AdmiralBot button and an Auto-merge switch that is off", async () => {
  stubChat();
  await opened();
  expect(await screen.findByRole("button", { name: tellLabel })).toBeTruthy();
  expect(mergeSwitch()!.getAttribute("aria-checked")).toBe("false");
});

test("a campaign AdmiralBot works on shows no button, and its commitment's switch only", async () => {
  stubChat();
  served = { ...campaign, commitment: working };
  render(<CampaignPage id="camp-1" title />);
  await screen.findByText(/AdmiralBot is working on this campaign/);
  expect(tellButton()).toBeNull();
  expect(screen.getAllByRole("switch", { name: /auto-merge/i })).toHaveLength(1);
});

test("an ended campaign with no commitment shows no button and no switch", async () => {
  stubChat();
  served = { ...campaign, ended: true };
  render(<CampaignPage id="camp-1" title />);
  await screen.findByText("Ended");
  expect(tellButton()).toBeNull();
  expect(mergeSwitch()).toBeNull();
});

test("the button asks to confirm the exact message, and Cancel sends nothing", async () => {
  stubChat();
  await opened();
  fireEvent.click(await screen.findByRole("button", { name: tellLabel }));
  const sheet = await screen.findByRole("dialog", { name: tellLabel });
  expect(within(sheet).getByText("work on acme/widgets#20")).toBeTruthy();
  fireEvent.click(within(sheet).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(calls.filter((c) => c.method === "POST")).toEqual([]);
});

test("confirming sends AdmiralBot 'work on <ref>' on the campaign's fleet, then shows Sent to AdmiralBot with a link to that chat, and never starts the chat", async () => {
  stubChat();
  await opened();
  await tell();
  await waitFor(() => expect(sends()).toHaveLength(1));
  expect(sends()[0]).toMatchObject({ path: "/api/v1/chat/zulu/messages", body: { text: "work on acme/widgets#20" } });
  expect((await screen.findAllByText(/Sent to AdmiralBot/)).length).toBeGreaterThan(0);
  expect(chatLinks().map((a) => a.getAttribute("href"))).toContain("/app/chat?fleet=zulu");
  expect(tellButton()).toBeNull();
  expect(mergeSwitch()).toBeNull();
  expect(starts()).toEqual([]);
});

test("with Auto-merge on the message asks for auto-merge", async () => {
  stubChat();
  await opened();
  fireEvent.click(await screen.findByRole("switch", { name: /auto-merge/i }));
  expect(mergeSwitch()!.getAttribute("aria-checked")).toBe("true");
  const sheet = await tell();
  expect(within(sheet).queryByText("work on acme/widgets#20 with auto-merge on")).toBeTruthy();
  await waitFor(() => expect(sends()).toHaveLength(1));
  expect(sends()[0].body).toEqual({ text: "work on acme/widgets#20 with auto-merge on" });
});

test("a campaign of another station sends through that station's relay and links its chat", async () => {
  go("/app/campaigns/camp-1", `?fleet=${COVE}:zulu`);
  stubChat();
  thisStation.value = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1";
  const chatStub = globalThis.fetch;
  vi.stubGlobal("fetch", async (path: string, init: RequestInit = {}) =>
    path.endsWith("/stations") ? json({ stations: [{ id: COVE, name: "Cove", fleets: [{ key: "zulu", name: "Westwind" }] }] }) : chatStub(path, init),
  );
  await loadStations();
  vi.stubGlobal("fetch", chatStub);
  render(<CampaignPage id="camp-1" title />);
  await tell();
  await waitFor(() => expect(sends()).toHaveLength(1));
  expect(sends()[0].path).toBe(`/api/v1/stations/${COVE}/chat/zulu/messages`);
  expect(sends()[0].body).toEqual({ text: "work on acme/widgets#20" });
  await screen.findAllByText(/Sent to AdmiralBot/);
  expect(chatLinks().map((a) => a.getAttribute("href"))).toContain(`/app/chat?fleet=${encodeURIComponent(`${COVE}:zulu`)}`);
});

test.each([
  ["not running", { fleet: "zulu", running: false, state: "", messages: [], questions: [] }],
  ["reporting it is not set up", { fleet: "zulu", running: true, state: "", messages: [], questions: [], error: "AdmiralBot's chat is not set up" }],
])("a chat that is %s sends nothing, says it isn't ready with a link to the chat screen, and never starts it", async (_, state) => {
  stubChat();
  chat = state;
  await opened();
  await tell();
  expect(await screen.findByText(notReady)).toBeTruthy();
  expect(chatLinks().map((a) => a.getAttribute("href"))).toContain("/app/chat?fleet=zulu");
  expect(sends()).toEqual([]);
  expect(starts()).toEqual([]);
  expect(screen.queryByText(/Sent to AdmiralBot/)).toBeNull();
  expect(tellButton()).toBeTruthy();
});

test("a 409 from the send says the chat isn't ready, with the link, and the button stays usable", async () => {
  stubChat();
  sendReply = () => json({ error: "Open the terminal to finish starting the chat" }, 409);
  await opened();
  await tell();
  expect(await screen.findByText(notReady)).toBeTruthy();
  expect(sends()).toHaveLength(1);
  expect(chatLinks().map((a) => a.getAttribute("href"))).toContain("/app/chat?fleet=zulu");
  expect(starts()).toEqual([]);
  expect(screen.queryByText(/Sent to AdmiralBot/)).toBeNull();
  expect(tellButton()).toBeTruthy();
});

test("a send the server refuses shows its message and the button stays usable", async () => {
  stubChat();
  sendReply = () => json({ error: "the chat relay is down" }, 500);
  await opened();
  await tell();
  expect((await screen.findByRole("alert")).textContent).toContain("the chat relay is down");
  expect(screen.queryByText(/Sent to AdmiralBot/)).toBeNull();
  expect(tellButton()).toBeTruthy();
});

test("a double tap on the confirm sends once", async () => {
  stubChat();
  await opened();
  fireEvent.click(await screen.findByRole("button", { name: tellLabel }));
  const confirm = within(await screen.findByRole("dialog", { name: tellLabel })).getByRole("button", { name: tellLabel });
  fireEvent.click(confirm);
  fireEvent.click(confirm);
  await screen.findAllByText(/Sent to AdmiralBot/);
  expect(sends()).toHaveLength(1);
});

const settle = async (ms = 0) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

afterEach(async () => {
  vi.useRealTimers();
  go("/app/campaigns", "");
  thisStation.value = "";
  vi.stubGlobal("fetch", async (path: string) => (path.endsWith("/stations") ? json({ stations: [] }) : json({ error: "gone" }, 404)));
  await loadStations();
});

test("after a send the page re-reads every few seconds until AdmiralBot's commitment shows, then the working line and its switch take over", async () => {
  vi.useFakeTimers();
  stubChat();
  render(<CampaignPage id="camp-1" title />);
  await settle();
  fireEvent.click(screen.getByRole("button", { name: tellLabel }));
  await settle();
  fireEvent.click(within(screen.getByRole("dialog", { name: tellLabel })).getByRole("button", { name: tellLabel }));
  await settle();
  expect(screen.getAllByText(/Sent to AdmiralBot/).length).toBeGreaterThan(0);
  const before = reads().length;

  await settle(3000);
  expect(reads().length).toBeGreaterThan(before);
  expect(screen.queryByText(/AdmiralBot is working on this campaign/)).toBeNull();

  served = { ...campaign, commitment: working };
  await settle(3000);
  expect(screen.getByText(/AdmiralBot is working on this campaign/)).toBeTruthy();
  expect(screen.queryByText(/Sent to AdmiralBot/)).toBeNull();
  expect(mergeSwitch()).toBeTruthy();
  expect(tellButton()).toBeNull();
});

test("when fast polling ends with no commitment, Send again shows and sends the message again", async () => {
  vi.useFakeTimers();
  stubChat();
  render(<CampaignPage id="camp-1" title />);
  await settle();
  fireEvent.click(screen.getByRole("button", { name: tellLabel }));
  await settle();
  fireEvent.click(within(screen.getByRole("dialog", { name: tellLabel })).getByRole("button", { name: tellLabel }));
  await settle();
  await settle(30_000);
  expect(screen.queryByRole("button", { name: "Send again" })).toBeNull();

  await settle(31_000);
  const again = screen.getByRole("button", { name: "Send again" });
  fireEvent.click(again);
  await settle();
  expect(sends()).toHaveLength(2);
});

test("a send answered after the page was left starts no polling of the campaign it left", async () => {
  vi.useFakeTimers();
  stubChat();
  let release = () => {};
  sendReply = () => new Promise<Response>((resolve) => (release = () => resolve(json({}, 200)))) as unknown as Response;
  const view = render(<CampaignPage id="camp-1" title />);
  await settle();
  fireEvent.click(screen.getByRole("button", { name: tellLabel }));
  await settle();
  fireEvent.click(within(screen.getByRole("dialog", { name: tellLabel })).getByRole("button", { name: tellLabel }));
  await settle();
  expect(sends()).toHaveLength(1);
  await act(async () => view.unmount());
  release();
  await settle();
  const after = reads().length;
  await settle(120_000);
  expect(reads()).toHaveLength(after);
});
