import { cleanup, render, screen } from "@testing-library/preact";
import { afterEach, expect, test } from "vitest";
import type { Item } from "./api";
import type { AnswerCard } from "./answerCard";
import type { Conversation } from "./conversation";
import { ConversationView } from "./ConversationView";

afterEach(cleanup);

const why = "Admiral can't answer this from here: the question offers no choices or fields to fill in";
const bare: Item = { id: "f", kind: "question", question: { text: "Post?", pending: true, unanswerable: why } };
const terminal: AnswerCard = { kind: "terminal", why };

const show = (conv: Conversation, card: AnswerCard = terminal, anchored = false) =>
  render(<ConversationView conv={conv} harness="copilot" anchored={anchored} working={false} card={card} ship={{ session: "why" }} openTerminal={() => undefined} loadOlder={() => undefined} />);

test("a question with no fields that the server cannot answer shows its why once, with Open terminal", () => {
  show({ state: "ok", items: [bare], more: false });

  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Open terminal" })).toHaveLength(1);
});

test("an unanswerable form with fields still shows its why once, with Open terminal", () => {
  const item: Item = { ...bare, question: { ...bare.question!, fields: [{ name: "when", title: "When", kind: "unknown", required: true }] } };
  show({ state: "ok", items: [item], more: false });

  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getByText("When")).toBeTruthy();
  expect(screen.getAllByRole("button", { name: "Open terminal" })).toHaveLength(1);
});

test("an unreadable conversation shows the card's why beside Open terminal", () => {
  show({ state: "unreadable", items: [], more: false });

  expect(screen.getByText("Admiral can't read this conversation")).toBeTruthy();
  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Open terminal" })).toHaveLength(1);
});

test("an empty anchored conversation shows the card's why beside Open terminal", () => {
  show({ state: "none", items: [], more: false }, terminal, true);

  expect(screen.getByText("No conversation recorded")).toBeTruthy();
  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Open terminal" })).toHaveLength(1);
});

test("an empty conversation that would show nothing still shows the card's why with Open terminal", () => {
  show({ state: "none", items: [], more: false });

  expect(screen.getAllByText(why)).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "Open terminal" })).toHaveLength(1);
});
