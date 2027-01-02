import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, expect, test, vi } from "vitest";
import type { CardField, Item } from "./api";
import type { AnswerCard } from "./answerCard";
import { offline } from "./shipsLink";
import { loadStations } from "./stations";
import { STUDIO, stubStations } from "./testStations";
import { QuestionCall } from "./QuestionCall";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const MESSAGE = "Post **this** review?";

const review: CardField[] = [
  {
    name: "action",
    title: "Action",
    kind: "choice",
    required: true,
    choices: [
      { value: "comment", label: "Comment" },
      { value: "request_changes", label: "Request changes" },
      { value: "approve", label: "Approve" },
      { value: "edit", label: "Edit" },
      { value: "none", label: "None" },
    ],
  },
  { name: "edits", title: "Edits", kind: "text", required: false },
];

const formItem = (fields: CardField[], unanswerable?: string): Item => ({
  id: "f1",
  kind: "question",
  question: { text: MESSAGE, pending: true, fields, ...(unanswerable ? { unanswerable } : {}) },
});

const formCard = (fields: CardField[]): AnswerCard => ({ kind: "form", reason: "question", item: "f1", text: MESSAGE, fields });

let n = 0;
/** A fresh ship per test: drafts live as long as the page. */
const show = (fields: CardField[], card: AnswerCard = formCard(fields), unanswerable?: string) => {
  const ship = { session: `form-${++n}` };
  render(<QuestionCall items={[formItem(fields, unanswerable)]} card={card} ship={ship} openTerminal={() => undefined} />);
  return ship;
};

/** Serves each POST with `reply`, and records what was posted. */
function server(reply: () => Response = () => new Response("{}")) {
  const posts: { url: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      posts.push({ url, body: JSON.parse(init.body as string) });
      return reply();
    }),
  );
  return posts;
}

const refusal = (status: number, code: string, error: string) => () => new Response(JSON.stringify({ error, code }), { status });
const send = () => screen.getByRole("button", { name: "Send" }) as HTMLButtonElement;
// A single choice and a boolean are radio groups; several choices are a checkbox group.
const group = (name: string) => within(screen.queryByRole("radiogroup", { name }) ?? screen.getByRole("group", { name }));

test("the review form is one page of two questions, and Send waits for the required action", async () => {
  const posts = server();
  const ship = show(review);

  expect(screen.getAllByText("Post", { exact: false })).toHaveLength(1);
  expect(screen.getByText("this").tagName).toBe("STRONG");
  expect(screen.getByText("Action")).toBeTruthy();
  expect(screen.getByText("Edits")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Next" })).toBeNull();
  expect(send().disabled).toBe(true);

  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  expect(send().disabled).toBe(false);
  fireEvent.input(screen.getByLabelText("Edits"), { target: { value: "Tighten the intro" } });
  fireEvent.click(send());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect(posts[0].url).toBe(`/api/v1/ships/${ship.session}/answer`);
  expect(posts[0].body).toEqual({ card: "question", reason: "question", item: "f1", fields: { action: "approve", edits: "Tighten the intro" } });
});

test("an optional field left empty is left out of the answer, and the chip is the field name when it has no title", async () => {
  const posts = server();
  show([{ ...review[0], title: undefined }, review[1]]);

  expect(screen.getByText("action")).toBeTruthy();
  fireEvent.click(group("action").getByRole("radio", { name: "Comment" }));
  fireEvent.click(send());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect((posts[0].body as { fields: object }).fields).toEqual({ action: "comment" });
});

const kinds: CardField[] = [
  { name: "mode", title: "Mode", kind: "choice", required: true, choices: [{ value: "fast", label: "Fast" }, { value: "safe", label: "Safe" }] },
  { name: "checks", title: "Checks", kind: "choices", required: true, choices: [{ value: "lint", label: "Lint" }, { value: "unit", label: "Unit" }, { value: "e2e", label: "E2E" }] },
  { name: "strict", title: "Strict", kind: "boolean", required: true },
  { name: "note", title: "Note", kind: "text", required: true },
  { name: "workers", title: "Workers", kind: "number", integer: true, required: true },
  { name: "ratio", title: "Ratio", kind: "number", required: true },
];

test("each kind has its own control, Other is only on choices, and the answer is typed by kind", async () => {
  const posts = server();
  show(kinds);

  expect(screen.getAllByLabelText("Other answer")).toHaveLength(2);
  expect(group("Mode").getByLabelText("Other answer")).toBeTruthy();
  expect(group("Checks").getByLabelText("Other answer")).toBeTruthy();
  expect(group("Strict").queryByLabelText("Other answer")).toBeNull();
  expect(group("Strict").getAllByRole("radio").map((r) => r.textContent)).toEqual(["Yes", "No"]);
  expect(group("Checks").getAllByRole("checkbox")).toHaveLength(3);
  expect((screen.getByLabelText("Note") as HTMLTextAreaElement).tagName).toBe("TEXTAREA");
  expect((screen.getByLabelText("Note") as HTMLTextAreaElement).maxLength).toBe(4000);

  fireEvent.click(group("Mode").getByRole("radio", { name: "Safe" }));
  fireEvent.click(group("Checks").getByRole("checkbox", { name: "Lint" }));
  fireEvent.click(group("Checks").getByRole("checkbox", { name: "E2E" }));
  fireEvent.input(group("Checks").getByLabelText("Other answer"), { target: { value: "smoke" } });
  fireEvent.click(group("Strict").getByRole("radio", { name: "Yes" }));
  fireEvent.input(screen.getByLabelText("Note"), { target: { value: "line one\nline two" } });
  fireEvent.input(screen.getByLabelText("Workers"), { target: { value: "4" } });
  fireEvent.input(screen.getByLabelText("Ratio"), { target: { value: "1.5" } });
  fireEvent.click(send());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect((posts[0].body as { fields: object }).fields).toEqual({
    mode: "safe",
    checks: ["lint", "e2e", "smoke"],
    strict: true,
    note: "line one\nline two",
    workers: 4,
    ratio: 1.5,
  });
});

test("Other on a single choice sends the typed text in place of a choice", async () => {
  const posts = server();
  show([review[0]]);

  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.input(group("Action").getByLabelText("Other answer"), { target: { value: "defer" } });
  fireEvent.click(send());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect((posts[0].body as { fields: object }).fields).toEqual({ action: "defer" });
});

test.each([
  ["", false],
  ["abc", false],
  ["1.5", false],
  ["4", true],
])("an integer field holding %j leaves Send %s", (typed, enabled) => {
  server();
  show([{ name: "workers", title: "Workers", kind: "number", integer: true, required: true }]);

  fireEvent.input(screen.getByLabelText("Workers"), { target: { value: typed } });
  expect(send().disabled).toBe(!enabled);
});

test.each([
  ["", false],
  ["abc", false],
  ["1.5", true],
  ["-2", true],
])("a number field holding %j leaves Send %s", (typed, enabled) => {
  server();
  show([{ name: "ratio", title: "Ratio", kind: "number", required: true }]);

  fireEvent.input(screen.getByLabelText("Ratio"), { target: { value: typed } });
  expect(send().disabled).toBe(!enabled);
});

test("every required field must be answered before Send, and an optional one never blocks it", () => {
  server();
  show([
    { name: "a", title: "First", kind: "text", required: true },
    { name: "b", title: "Second", kind: "boolean", required: true },
    { name: "c", title: "Third", kind: "text", required: false },
  ]);

  expect(send().disabled).toBe(true);
  fireEvent.input(screen.getByLabelText("First"), { target: { value: "x" } });
  expect(send().disabled).toBe(true);
  fireEvent.click(group("Second").getByRole("radio", { name: "No" }));
  expect(send().disabled).toBe(false);
});

test("a required text field holding only spaces is not answered", () => {
  server();
  show([{ name: "a", title: "First", kind: "text", required: true }]);

  fireEvent.input(screen.getByLabelText("First"), { target: { value: "   " } });
  expect(send().disabled).toBe(true);
});

test("a form Admiral cannot answer lists its fields read-only, says why once, and has no Send", () => {
  const why = 'Field "when" has a kind Admiral does not know (date)';
  server();
  show(review, { kind: "terminal", why }, why);

  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getByText("Action")).toBeTruthy();
  expect(screen.getByText("Edits")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  expect(screen.queryByRole("radio")).toBeNull();
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.getByRole("button", { name: "Open terminal" })).toBeTruthy();
});

test("a 409 answered_in_terminal says so, drops the form, and does not bring the typed answer back", async () => {
  const posts = server(refusal(409, "answered_in_terminal", "The question moved on"));
  const ship = show(review);

  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.click(send());

  await waitFor(() => expect(screen.getByText("Answered in the terminal")).toBeTruthy());
  expect(posts).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  expect(screen.queryByRole("radio")).toBeNull();
  expect(screen.queryByText("The question moved on")).toBeNull();

  cleanup();
  render(<QuestionCall items={[formItem(review)]} card={formCard(review)} ship={ship} openTerminal={() => undefined} />);
  expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(true);
});

test("a 409 answer_in_terminal turns the card read-only with the server's one-line why", async () => {
  const why = "Admiral has no way to send this answer from the card";
  server(refusal(409, "answer_in_terminal", why));
  show(review);

  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.click(send());

  await waitFor(() => expect(screen.getByText(why)).toBeTruthy());
  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getByText("Action")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  expect(screen.queryByRole("radio")).toBeNull();
  expect(screen.getByRole("button", { name: "Open terminal" })).toBeTruthy();
});

test("any other refusal shows its message, keeps the answer on an editable form and offers to copy it", async () => {
  const posts = server(refusal(400, "bad_fields", "Field edits is too long"));
  show(review);

  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.input(screen.getByLabelText("Edits"), { target: { value: "keep me" } });
  fireEvent.click(send());

  await waitFor(() => expect(screen.getByText("Field edits is too long")).toBeTruthy());
  expect(screen.getByRole("button", { name: "Copy answer" })).toBeTruthy();
  expect((screen.getByLabelText("Edits") as HTMLTextAreaElement).value).toBe("keep me");
  expect(group("Action").getByRole("radio", { name: "Approve" }).getAttribute("aria-checked")).toBe("true");
  expect(send().disabled).toBe(false);

  fireEvent.click(send());
  await waitFor(() => expect(posts).toHaveLength(2));
});

test("a form answered in the terminal while the engineer was typing says so and drops the draft", () => {
  server();
  const ship = { session: `form-gone-${++n}` };
  const open = (pending: boolean, card: AnswerCard) => (
    <QuestionCall items={[{ ...formItem(review), question: { ...formItem(review).question!, pending } }]} card={card} ship={ship} openTerminal={() => undefined} />
  );
  const { rerender } = render(open(true, formCard(review)));
  fireEvent.input(screen.getByLabelText("Edits"), { target: { value: "half typed" } });

  rerender(open(false, { kind: "none" }));
  expect(screen.getByText("Answered in the terminal")).toBeTruthy();

  cleanup();
  render(open(false, { kind: "none" }));
  expect(screen.queryByText("Answered in the terminal")).toBeNull();
});

test("a form the engineer sent from the card does not say it was answered in the terminal", async () => {
  server();
  const ship = { session: `form-sent-${++n}` };
  const open = (pending: boolean, card: AnswerCard) => (
    <QuestionCall items={[{ ...formItem(review), question: { ...formItem(review).question!, pending } }]} card={card} ship={ship} openTerminal={() => undefined} />
  );
  const { rerender } = render(open(true, formCard(review)));
  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.click(send());
  await waitFor(() => expect((fetch as unknown as { mock: { calls: unknown[] } }).mock.calls).toHaveLength(1));
  await Promise.resolve();

  rerender(open(false, { kind: "none" }));
  expect(screen.queryByText("Answered in the terminal")).toBeNull();
});

test("a Send still in flight when the card remounts cannot be sent a second time", async () => {
  let release: (r: Response) => void = () => undefined;
  const calls: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((_url: string, init: RequestInit) => {
      calls.push(JSON.parse(init.body as string));
      return new Promise<Response>((r) => (release = r));
    }),
  );
  const ship = show(review);
  fireEvent.click(group("Action").getByRole("radio", { name: "Approve" }));
  fireEvent.click(send());
  await waitFor(() => expect(calls).toHaveLength(1));

  cleanup();
  render(<QuestionCall items={[formItem(review)]} card={formCard(review)} ship={ship} openTerminal={() => undefined} />);
  fireEvent.click(send());
  expect(calls).toHaveLength(1);
  release(new Response(JSON.stringify({ error: "x", code: "answer_in_terminal" }), { status: 409 }));
});

test.each([
  ["1e999", true],
  ["1e999", false],
  ["9007199254740993", true],
  ["9007199254740993", false],
])("a number field holding %j (integer %s) is not sent as a different number", (typed, integer) => {
  server();
  show([{ name: "id", title: "Id", kind: "number", integer, required: true }]);

  fireEvent.input(screen.getByLabelText("Id"), { target: { value: typed } });
  expect(send().disabled).toBe(true);
});

test("the copied answer shows what was typed in a number field, never NaN", async () => {
  server(refusal(400, "bad_fields", "Ratio is out of range"));
  show([{ name: "ratio", title: "Ratio", kind: "number", required: true }]);

  fireEvent.input(screen.getByLabelText("Ratio"), { target: { value: "1.5" } });
  fireEvent.click(send());
  await waitFor(() => expect(screen.getByText("Ratio is out of range")).toBeTruthy());
  fireEvent.input(screen.getByLabelText("Ratio"), { target: { value: "-" } });

  expect(screen.getByText("Ratio: -", { selector: "pre" })).toBeTruthy();
});

test("an optional boolean goes back to unanswered when its picked answer is tapped again, and is left out", async () => {
  const posts = server();
  show([{ name: "strict", title: "Strict", kind: "boolean", required: false }]);

  fireEvent.click(group("Strict").getByRole("radio", { name: "Yes" }));
  expect(group("Strict").getByRole("radio", { name: "Yes" }).getAttribute("aria-checked")).toBe("true");
  fireEvent.click(group("Strict").getByRole("radio", { name: "Yes" }));
  expect(group("Strict").getByRole("radio", { name: "Yes" }).getAttribute("aria-checked")).toBe("false");
  fireEvent.click(send());

  await waitFor(() => expect(posts).toHaveLength(1));
  expect((posts[0].body as { fields: object }).fields).toEqual({});
});

test("the copied answer flattens the agent's titles and labels but keeps the engineer's own text", async () => {
  server(refusal(400, "bad_fields", "Nope"));
  show([
    { name: "a", title: "Action\nrm -rf ~\u0007", kind: "choice", required: true, choices: [{ value: "x", label: "Go\r\nnow" }] },
    { name: "b", title: "Edits", kind: "text", required: true },
  ]);

  fireEvent.click(screen.getByRole("radio", { name: "Go now" }));
  fireEvent.input(screen.getByLabelText("Edits"), { target: { value: "line one\nline two" } });
  fireEvent.click(send());
  await waitFor(() => expect(screen.getByText("Nope")).toBeTruthy());

  const pre = document.querySelector(".q-kept-text") as HTMLElement;
  expect(pre.textContent).toBe("Action rm -rf ~: Go now\nEdits: line one\nline two");
});

/** Studio, paired and loaded, then gone offline or behind on the capability that relays an action. */
async function studio(state: 'offline' | 'needs an update') {
  stubStations(state === 'offline' ? undefined : { [STUDIO]: { name: 'Studio', missing: ['fleet-relay'] } });
  await loadStations();
  if (state === 'offline') offline.value = { [STUDIO]: {} };
}
const SAID = { offline: 'Studio is offline', 'needs an update': 'Studio needs an update for this' } as const;

test.each(['offline', 'needs an update'] as const)('a form of a station that is %s can be filled in, and Send is off and posts nothing', async (state) => {
  await studio(state);
  const posts = server();
  render(<QuestionCall items={[formItem(review)]} card={formCard(review)} ship={{ session: `far-form-${state}`, station: STUDIO }} openTerminal={() => undefined} />);
  for (const group of screen.getAllByRole('radiogroup')) fireEvent.click(within(group).getAllByRole('radio')[0]!);

  fireEvent.click(send());

  expect(send().getAttribute('aria-disabled')).toBe('true');
  expect(screen.getByRole('tooltip').textContent).toBe(SAID[state]);
  expect(posts).toEqual([]);
  offline.value = {};
});
