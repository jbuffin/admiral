import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/preact";
import { afterEach, expect, test, vi } from "vitest";
import { SLOW_TIMEOUT_MS, type Item } from "./api";
import { silentStation } from "./testRelay";
import type { AnswerCard } from "./answerCard";
import { QuestionCall } from "./QuestionCall";
import { ReasonContext } from "./Button";
import { offline } from "./shipsLink";
import { loadStations } from "./stations";
import { STUDIO, stubStations } from "./testStations";

afterEach(() => {
  offline.value = {};
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const asked = [
  {
    id: "q1",
    text: "Which color?",
    header: "Color",
    options: ["Red", "Green", "Blue"],
    multiSelect: false,
  },
  {
    id: "q2",
    text: "Which toppings?",
    header: "Toppings",
    options: ["Cheese", "Olives", "Mushrooms"],
    multiSelect: true,
  },
  {
    id: "q3",
    text: "Which size?",
    header: "Size",
    options: ["Small", "Large"],
    multiSelect: false,
  },
];

const items: Item[] = asked.map((q) => ({
  id: q.id,
  kind: "question",
  question: {
    text: q.text,
    header: q.header,
    multiSelect: q.multiSelect,
    pending: true,
    options: q.options.map((label) => ({ label })),
  },
}));

const card: AnswerCard = {
  kind: "question",
  reason: "permission:AskUserQuestion",
  item: "q1",
  text: asked[0].text,
  options: asked[0].options,
  descriptions: [],
  questions: asked.map((q) => ({
    id: q.id,
    header: q.header,
    text: q.text,
    multiSelect: q.multiSelect,
    options: q.options,
    descriptions: q.options.map(() => ""),
    other: true,
  })),
};

test("a three-question call is stepped through, reviewed, and answered with one request", async () => {
  const posts: { url: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      posts.push({ url, body: JSON.parse(init.body as string) });
      return new Response("{}");
    }),
  );
  render(
    <QuestionCall
      items={items}
      card={card}
      ship={{ session: "s1" }}
      openTerminal={() => undefined}
    />,
  );
  const next = () =>
    fireEvent.click(screen.getByRole("button", { name: "Next" }));

  expect(screen.getByText("Question 1 of 3")).toBeTruthy();
  expect(
    (screen.getByRole("button", { name: "Next" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  fireEvent.click(screen.getByRole("radio", { name: /^Green/ }));
  next();
  fireEvent.click(screen.getByRole("checkbox", { name: /^Cheese/ }));
  fireEvent.click(screen.getByRole("checkbox", { name: /^Mushrooms/ }));
  next();
  fireEvent.input(screen.getByLabelText("Other answer"), {
    target: { value: "Medium, thanks" },
  });
  next();

  expect(screen.getByText("Review your answers")).toBeTruthy();
  const review = within(screen.getByRole("list"));
  expect(review.getByText("→ Green")).toBeTruthy();
  expect(review.getByText("→ Cheese, Mushrooms")).toBeTruthy();
  expect(review.getByText("→ Medium, thanks")).toBeTruthy();
  expect(posts).toEqual([]);

  fireEvent.click(screen.getByRole("button", { name: "Submit answers" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe("/api/v1/ships/s1/answer");
  expect(posts[0].body).toEqual({
    card: "question",
    reason: "permission:AskUserQuestion",
    item: "q1",
    answers: [
      { options: [2] },
      { options: [1, 3] },
      { options: [], other: "Medium, thanks" },
    ],
  });
});

interface Asked {
  header: string;
  text: string;
  options: string[];
  descriptions?: string[];
  multi?: boolean;
  answer?: string;
}

const callOf = (asked: Asked[], pending = true): Item[] =>
  asked.map((q, i) => ({
    id: `c#${i}`,
    kind: "question",
    question: {
      text: q.text,
      header: q.header,
      multiSelect: q.multi ?? false,
      pending,
      ...(q.answer === undefined ? {} : { answer: q.answer }),
      options: q.options.map((label, n) => ({
        label,
        description: q.descriptions?.[n] ?? "",
      })),
    },
  }));

const cardOf = (
  asked: Asked[],
  reason = "permission:AskUserQuestion",
): AnswerCard => ({
  kind: "question",
  reason,
  item: "c#0",
  text: asked[0].text,
  options: asked[0].options,
  descriptions: asked[0].descriptions ?? [],
  questions: asked.map((q, i) => ({
    id: `c#${i}`,
    header: q.header,
    text: q.text,
    multiSelect: q.multi ?? false,
    options: q.options,
    descriptions: q.descriptions ?? q.options.map(() => ""),
    other: true,
  })),
});

const four: Asked[] = [
  {
    header: "Color",
    text: "Which color?",
    options: ["Red", "Green", "Blue"],
    descriptions: ["A **bold** color", "A fresh color", "A calm color"],
  },
  {
    header: "Toppings",
    text: "Which toppings?",
    options: ["Cheese", "Olives", "Mushrooms"],
    multi: true,
    descriptions: ["Use `melted`", "Briny", "Earthy"],
  },
  {
    header: "Size",
    text: "Which size?",
    options: ["Small", "Large"],
    descriptions: ["One person", "To share"],
  },
  {
    header: "Delivery",
    text: "How to deliver?",
    options: ["Pickup", "Courier"],
    descriptions: ["Collect it", "To the door"],
  },
];

// A button's pending key outlives its test for a moment, so each test names its own session.
const stubPosts = (reply: () => Response = () => new Response("{}")) => {
  const posts: { url: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      posts.push({ url, body: JSON.parse(init.body as string) });
      return reply();
    }),
  );
  return posts;
};

test("a four-question call renders descriptions as Markdown, goes Back from the review to the last question, and sends every answer in one request", async () => {
  const posts = stubPosts();
  render(
    <QuestionCall
      items={callOf(four)}
      card={cardOf(four)}
      ship={{ session: "four" }}
      openTerminal={() => undefined}
    />,
  );
  const go = async (button: string, screenText: string) => {
    fireEvent.click(screen.getByRole("button", { name: button }));
    await screen.findByText(screenText);
  };

  expect(screen.getByText("Question 1 of 4")).toBeTruthy();
  expect(
    screen.getByRole("radio", { name: /^Red/ }).querySelector("strong")
      ?.textContent,
  ).toBe("bold");
  fireEvent.click(screen.getByRole("radio", { name: /^Green/ }));
  await go("Next", "Question 2 of 4");
  expect(
    screen.getByRole("checkbox", { name: /^Cheese/ }).querySelector("code")
      ?.textContent,
  ).toBe("melted");
  fireEvent.click(screen.getByRole("checkbox", { name: /^Cheese/ }));
  fireEvent.click(screen.getByRole("checkbox", { name: /^Mushrooms/ }));
  await go("Next", "Question 3 of 4");
  fireEvent.input(screen.getByLabelText("Other answer"), {
    target: { value: "Medium, thanks" },
  });
  await go("Next", "Question 4 of 4");
  fireEvent.click(screen.getByRole("radio", { name: /^Courier/ }));
  await go("Next", "Review your answers");

  expect(
    Array.from(document.querySelectorAll(".q-review-a")).map(
      (e) => e.textContent,
    ),
  ).toEqual([
    "→ Green",
    "→ Cheese, Mushrooms",
    "→ Medium, thanks",
    "→ Courier",
  ]);
  expect(posts).toEqual([]);
  await go("Back", "Question 4 of 4");
  expect(
    screen
      .getByRole("radio", { name: /^Courier/ })
      .getAttribute("aria-checked"),
  ).toBe("true");
  await go("Next", "Review your answers");

  fireEvent.click(screen.getByRole("button", { name: "Submit answers" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({
    card: "question",
    reason: "permission:AskUserQuestion",
    item: "c#0",
    answers: [
      { options: [2] },
      { options: [1, 3] },
      { options: [], other: "Medium, thanks" },
      { options: [2] },
    ],
  });
});

test("inline code in a card option's description picks the option without copying", async () => {
  const writeText = vi.fn(async (_text: string) => {});
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  });
  const posts = stubPosts();
  const asked: Asked[] = [
    {
      header: "Tool",
      text: "Which tool?",
      options: ["pnpm", "npm"],
      descriptions: ["Use `pnpm i`", "Plain"],
      multi: true,
    },
  ];
  render(
    <QuestionCall
      items={callOf(asked)}
      card={cardOf(asked)}
      ship={{ session: "card-code" }}
      openTerminal={() => undefined}
    />,
  );
  const option = screen.getByRole("checkbox", { name: /^pnpm/ });
  expect(
    option.querySelector('[role="button"], [tabindex], [aria-description]'),
  ).toBeNull();
  fireEvent.click(option.querySelector("code")!);
  await act(async () => {});
  expect(option.getAttribute("aria-checked")).toBe("true");
  expect(writeText).not.toHaveBeenCalled();
  expect(posts).toEqual([]);
});

test("one single-choice question answers on the tap of an option, with its number", async () => {
  const posts = stubPosts();
  const one: Asked[] = [
    { header: "Q", text: "Which color?", options: ["Red", "Green", "Blue"] },
  ];
  render(
    <QuestionCall
      items={callOf(one)}
      card={cardOf(one, "question")}
      ship={{ session: "one" }}
      openTerminal={() => undefined}
    />,
  );

  expect(screen.getByRole("button", { name: "Red" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Green" }));
  fireEvent.click(screen.getByRole("button", { name: "Green" }));
  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].body).toEqual({
    card: "question",
    reason: "question",
    item: "c#0",
    option: 2,
  });
  expect(
    (screen.getByRole("button", { name: "Blue" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
});

test("a refused answer leaves the questions in place with the reason and an Open terminal button", async () => {
  const posts = stubPosts(
    () =>
      new Response(
        '{"error":"the menu is not on this call: answer it in the terminal"}',
        { status: 409 },
      ),
  );
  const open = vi.fn();
  const two = four.slice(0, 1).concat(four.slice(2, 3));
  render(
    <QuestionCall
      items={callOf(two)}
      card={cardOf(two)}
      ship={{ session: "refused" }}
      openTerminal={open}
    />,
  );

  fireEvent.click(screen.getByRole("radio", { name: /^Red/ }));
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.click(await screen.findByRole("radio", { name: /^Large/ }));
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Submit answers" }),
  );

  expect((await screen.findByRole("alert")).textContent).toContain("terminal");
  expect(screen.getByText("Which color?")).toBeTruthy();
  expect(screen.getByText("Which size?")).toBeTruthy();
  expect(posts).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "Open terminal" }));
  expect(open).toHaveBeenCalledOnce();
});

test("an answered call is the read-only record: chips, rendered descriptions, chosen marks and the free text", () => {
  const answered = four.map((q, i) => ({
    ...q,
    answer: ["Green", "Cheese, Mushrooms", "Medium, thanks", "Courier"][i],
  }));
  render(
    <QuestionCall
      items={callOf(answered, false)}
      card={{ kind: "none" }}
      ship={{ session: "record" }}
      openTerminal={() => undefined}
    />,
  );

  expect(screen.queryByRole("button", { name: "Next" })).toBeNull();
  expect(
    Array.from(document.querySelectorAll(".q-chip")).map((e) => e.textContent),
  ).toEqual(["Color", "Toppings", "Size", "Delivery"]);
  expect(document.querySelector(".q-desc strong")?.textContent).toBe("bold");
  expect(document.querySelector(".q-desc code")?.textContent).toBe("melted");
  const chosen = screen
    .getAllByRole("listitem")
    .filter((li) => li.textContent?.includes("(chosen)"));
  expect(chosen.map((li) => li.querySelector("strong")?.textContent)).toEqual([
    "Green",
    "Cheese",
    "Mushrooms",
    "Courier",
  ]);
  expect(screen.getByText("Other: Medium, thanks")).toBeTruthy();
});

const refusedInTerminal = () =>
  new Response(
    '{"error":"the menu is not on its first question with nothing chosen: answer in the terminal"}',
    { status: 409 },
  );
const longOther = `Medium, but ${"only if the crust is thin and the sauce is light; ".repeat(5)}thanks`;

// Answers the first and last of `four` (Red, then Other) and submits, which the stubbed server refuses.
const answerAndGetRefused = async (session: string) => {
  const two = four.slice(0, 1).concat(four.slice(2, 3));
  const view = render(
    <QuestionCall
      items={callOf(two)}
      card={cardOf(two)}
      ship={{ session }}
      openTerminal={() => undefined}
    />,
  );
  fireEvent.click(screen.getByRole("radio", { name: /^Red/ }));
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.input(await screen.findByLabelText("Other answer"), {
    target: { value: longOther },
  });
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Submit answers" }),
  );
  await screen.findByRole("alert");
  return { two, ...view };
};

const stubClipboard = () => {
  const writeText = vi.fn(async (_text: string) => {});
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  });
  return writeText;
};

const shownAsPicked = (label: RegExp) =>
  screen
    .queryAllByRole("radio", { name: label })
    .some((e) => e.getAttribute("aria-checked") === "true") ||
  screen
    .queryAllByRole("listitem")
    .some(
      (li) =>
        label.test(li.textContent ?? "") &&
        (li.textContent ?? "").includes("(chosen)"),
    );

test("a refused answer keeps the engineer's picks and the whole Other text on the card, and copies the typed answer", async () => {
  const setItem = vi.spyOn(Storage.prototype, "setItem");
  const writeText = stubClipboard();
  const posts = stubPosts(refusedInTerminal);
  await answerAndGetRefused("keep-picks");

  expect(posts).toHaveLength(1);
  expect(shownAsPicked(/^Red/), "the refused card shows Red as picked").toBe(
    true,
  );
  expect(
    document.body.textContent,
    "the refused card shows the whole Other text",
  ).toContain(longOther);
  fireEvent.click(screen.getByRole("button", { name: /copy/i }));
  await waitFor(() =>
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining(longOther)),
  );
  expect(
    setItem,
    "nothing is written to browser storage",
  ).not.toHaveBeenCalled();
});

test("the typed answer is still on the card after it unmounts and mounts again for the same ship and call, and not on another ship's", async () => {
  const writeText = stubClipboard();
  const posts = stubPosts(refusedInTerminal);
  const { two, unmount } = await answerAndGetRefused("keep-remount");
  unmount();

  const again = render(
    <QuestionCall
      items={callOf(two)}
      card={cardOf(two)}
      ship={{ session: "keep-remount" }}
      openTerminal={() => undefined}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: /copy/i }));
  await waitFor(() =>
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining(longOther)),
  );
  expect(posts).toHaveLength(1);
  again.unmount();

  render(
    <QuestionCall
      items={callOf(two)}
      card={cardOf(two)}
      ship={{ session: "keep-elsewhere" }}
      openTerminal={() => undefined}
    />,
  );
  expect(
    screen.getByRole("radio", { name: /^Red/ }).getAttribute("aria-checked"),
  ).toBe("false");
  expect(screen.queryByRole("button", { name: /copy/i })).toBeNull();
  expect(document.body.textContent).not.toContain(longOther);
});

test("after a refusal the form can be edited and sent again, and a second refusal shows its own reason", async () => {
  const replies = [
    refusedInTerminal,
    () =>
      new Response('{"error":"the pane moved on: answer in the terminal"}', {
        status: 409,
      }),
  ];
  const posts = stubPosts(() => (replies.shift() ?? refusedInTerminal)());
  await answerAndGetRefused("edit-and-resend");

  fireEvent.click(screen.getByRole("radio", { name: /^Green/ }));
  fireEvent.input(screen.getAllByLabelText("Other answer")[1], {
    target: { value: "Large, please" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send answers" }));

  await waitFor(() => expect(posts).toHaveLength(2));
  expect(posts[1].body).toMatchObject({
    answers: [{ options: [2] }, { options: [], other: "Large, please" }],
  });
  await waitFor(() =>
    expect(screen.getByRole("alert").textContent).toContain(
      "the pane moved on",
    ),
  );
  expect(screen.getByRole("button", { name: "Send answers" })).toBeTruthy();
});

test("a lone single-choice option that is tapped and refused shows as picked", async () => {
  const posts = stubPosts(refusedInTerminal);
  const one = four.slice(2, 3);
  render(
    <QuestionCall
      items={callOf(one)}
      card={cardOf(one)}
      ship={{ session: "lone-refused" }}
      openTerminal={() => undefined}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /^Large/ }));
  await screen.findByRole("alert");

  expect(posts).toHaveLength(1);
  expect(
    screen.getByRole("radio", { name: /^Large/ }).getAttribute("aria-checked"),
  ).toBe("true");
});

test("an answer to another station's question outwaits the relay, and names the station that did not answer", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const relayGivesUp = silentStation();
  render(
    <QuestionCall
      items={items.slice(0, 1)}
      card={{ ...card, questions: card.questions.slice(0, 1) }}
      ship={{ station: "b".repeat(32), session: "asked-away" }}
      openTerminal={() => undefined}
    />,
  );

  fireEvent.click(screen.getByRole("button", { name: "Green" }));
  await act(async () => void (await vi.advanceTimersByTimeAsync(SLOW_TIMEOUT_MS)));
  relayGivesUp("Outpost did not answer in time");

  expect((await screen.findByRole("alert")).textContent).toContain("Outpost did not answer in time");
});

const lone: Asked[] = [{ header: "Q", text: "Which color?", options: ["Red", "Green", "Blue"] }];
const refusal = (code: string, error: string) => () => new Response(JSON.stringify({ error, code }), { status: 409 });

test("a lone single-choice question answered in the terminal first says so and drops its draft", async () => {
  const posts = stubPosts(refusal("answered_in_terminal", "The question moved on"));
  const ship = { session: "lone-answered" };
  const view = () => <QuestionCall items={callOf(lone)} card={cardOf(lone, "question")} ship={ship} openTerminal={() => undefined} />;
  const { unmount } = render(view());

  fireEvent.click(screen.getByRole("button", { name: "Green" }));
  await waitFor(() => expect(screen.getByText("Answered in the terminal")).toBeTruthy());
  expect(posts).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "Send answers" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Copy answer" })).toBeNull();
  expect(screen.queryByText("The question moved on")).toBeNull();

  unmount();
  render(view());
  expect(screen.queryByText("Answered in the terminal")).toBeNull();
  expect(screen.getByRole("button", { name: "Green" }).getAttribute("aria-checked")).not.toBe("true");
});

test("a lone single-choice question the server cannot answer from the card goes read-only with the server's why", async () => {
  const why = "Admiral has no way to send this answer from the card";
  stubPosts(refusal("answer_in_terminal", why));
  render(<QuestionCall items={callOf(lone)} card={cardOf(lone, "question")} ship={{ session: "lone-readonly" }} openTerminal={() => undefined} />);

  fireEvent.click(screen.getByRole("button", { name: "Green" }));
  await waitFor(() => expect(screen.getByText(why)).toBeTruthy());
  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "Green" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Send answers" })).toBeNull();
  expect(screen.getByRole("button", { name: "Open terminal" })).toBeTruthy();
});

/** Studio, paired and loaded, then gone offline or behind on the capability that relays an action. */
async function studio(state: 'offline' | 'needs an update') {
  stubStations(state === 'offline' ? undefined : { [STUDIO]: { name: 'Studio', missing: ['fleet-relay'] } });
  await loadStations();
  if (state === 'offline') offline.value = { [STUDIO]: {} };
}
const SAID = { offline: 'Studio is offline', 'needs an update': 'Studio needs an update for this' } as const;

const away = (asked: Asked[], session: string) => (
  <QuestionCall items={callOf(asked)} card={cardOf(asked, "question")} ship={{ session, station: STUDIO }} openTerminal={() => undefined} />
);

test.each(["offline", "needs an update"] as const)("a lone question of a station that is %s sends on neither a tap of an option nor Send, and says why", async (state) => {
  await studio(state);
  const posts = stubPosts();
  render(away([four[0]!], `lone-${state}`));

  const option = screen.getByRole("button", { name: /^Green/ });
  expect(option.getAttribute("aria-disabled")).toBe("true");
  fireEvent.click(option);
  expect(screen.getByRole("tooltip").textContent).toBe(SAID[state]);
  fireEvent.input(screen.getByLabelText("Other answer"), { target: { value: "Mauve" } });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));

  expect(screen.getByRole("button", { name: "Send" }).getAttribute("aria-disabled")).toBe("true");
  expect(posts).toEqual([]);
});

test("a several-question call of an offline station can be stepped through under a shared reason, and only Submit is off", async () => {
  await studio("offline");
  const posts = stubPosts();
  render(<ReasonContext.Provider value={SAID.offline}>{away(four, "stepped")}</ReasonContext.Provider>);

  for (const name of [/^Green/, /^Cheese/, null, /^Courier/]) {
    if (name) {
      const option = screen.getByRole(/Cheese/.test(String(name)) ? "checkbox" : "radio", { name });
      expect(option.getAttribute("aria-disabled")).toBeNull();
      fireEvent.click(option);
    } else fireEvent.input(screen.getByLabelText("Other answer"), { target: { value: "Medium" } });
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
  }
  fireEvent.click(screen.getByRole("button", { name: "Back" }));
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  fireEvent.click(screen.getByRole("button", { name: "Submit answers" }));

  expect(screen.getByRole("tooltip").textContent).toBe(SAID.offline);
  expect(posts).toEqual([]);
});

test("after a refusal, a station that has since gone offline turns Send answers off and leaves Copy answer usable", async () => {
  await studio("offline");
  offline.value = {};
  const posts = stubPosts(() => new Response(JSON.stringify({ error: "That answer is not valid." }), { status: 400 }));
  render(<ReasonContext.Provider value={undefined}>{away([four[0]!], "refused-then-gone")}</ReasonContext.Provider>);
  fireEvent.click(screen.getByRole("button", { name: /^Green/ }));
  await screen.findByRole("alert");

  await act(async () => void (offline.value = { [STUDIO]: {} }));
  fireEvent.click(screen.getByRole("button", { name: "Send answers" }));

  expect(screen.getByRole("button", { name: "Send answers" }).getAttribute("aria-disabled")).toBe("true");
  expect(screen.getByRole("button", { name: "Copy answer" }).getAttribute("aria-disabled")).toBeNull();
  expect(posts).toHaveLength(1);
});
