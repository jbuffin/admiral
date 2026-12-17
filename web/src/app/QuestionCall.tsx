import type { ComponentChildren as ReactNode } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { call as post, shipUrl, SLOW_TIMEOUT_MS, type Item } from "./api";
import type { AnswerCard, CardQuestion } from "./answerCard";
import { Actions, Button } from "./Button";
import { MarkdownView } from "./MarkdownView";
import { copyOutcome } from "./remoteTailscale";
import { selectText } from "./selectText";
import { questionCallView, type QuestionView } from "./questionView";
import { otherStation, shipKey, type ShipAddress } from "./shipAddress";

function Header({ view }: { view: QuestionView }) {
  return (
    <>
      {view.header ? <span class="q-chip">{view.header}</span> : null}
      <MarkdownView variant="restricted" src={view.text} class="q-text" />
    </>
  );
}

/** One question as the transcript keeps it: what was asked, which options were chosen, and any free-text answer. */
function ReadOnlyQuestion({ view }: { view: QuestionView }) {
  return (
    <div class="q-block">
      <Header view={view} />
      <ul class="q-options">
        {view.options.map((o) => (
          <li key={o.label} class={`q-option${o.chosen ? " chosen" : ""}`}>
            <span class="q-mark" aria-hidden="true">
              {o.chosen ? "✔" : view.multiSelect ? "☐" : "○"}
            </span>
            <span class="q-label">
              <strong>{o.label}</strong>
              {o.chosen ? <span class="visually-hidden"> (chosen)</span> : null}
              {o.description ? (
                <MarkdownView
                  variant="restricted"
                  src={o.description}
                  class="muted q-desc"
                />
              ) : null}
            </span>
          </li>
        ))}
      </ul>
      {view.freeText !== undefined ? (
        <p class="q-free">Other: {view.freeText}</p>
      ) : null}
    </div>
  );
}

interface Pick {
  picked: number[];
  other: string;
  otherOn: boolean;
}
const blank = (): Pick => ({ picked: [], other: "", otherOn: false });
const answered = (q: CardQuestion, p: Pick) =>
  q.multiSelect
    ? p.picked.length > 0 || (p.otherOn && p.other.trim() !== "")
    : p.picked.length === 1 || (p.otherOn && p.other.trim() !== "");

const chosen = (q: CardQuestion, p: Pick) =>
  [
    ...p.picked.map((n) => q.options[n - 1]),
    ...(p.otherOn && p.other.trim() ? [p.other.trim()] : []),
  ].join(", ");

interface Draft {
  step: number;
  picks: Pick[];
  /** The server's reason for refusing the answer, once it has; the form stays editable beside it. */
  refused: string;
}
const fresh = (qs: CardQuestion[]): Draft => ({
  step: 0,
  picks: qs.map(blank),
  refused: "",
});

// Drafts live as long as the page, so a card that unmounts and mounts again keeps the engineer's answer; nothing is written to browser storage.
const drafts = new Map<string, Draft>();

interface BlockProps {
  q: CardQuestion;
  view: QuestionView;
  pick: Pick;
  busy: boolean;
  /** A lone single-choice question answers on the tap of its option. */
  direct: boolean;
  update: (p: Pick) => void;
  tap: (n: number) => void;
  send?: ReactNode;
}

function QuestionBlock({
  q,
  view,
  pick,
  busy,
  direct,
  update,
  tap,
  send,
}: BlockProps) {
  const toggle = (n: number) => {
    if (q.multiSelect)
      update({
        ...pick,
        picked: pick.picked.includes(n)
          ? pick.picked.filter((x) => x !== n)
          : [...pick.picked, n].sort((a, b) => a - b),
      });
    else update({ ...pick, picked: [n], other: "", otherOn: false });
  };
  return (
    <div class="q-block">
      <Header view={view} />
      <div
        class="q-options"
        role={q.multiSelect ? "group" : "radiogroup"}
        aria-label={q.text}
      >
        {q.options.map((label, i) => {
          const on = pick.picked.includes(i + 1);
          return (
            <button
              key={i}
              type="button"
              class={`card-option${on ? " on" : ""}`}
              role={q.multiSelect ? "checkbox" : direct ? undefined : "radio"}
              aria-checked={q.multiSelect || !direct ? on : undefined}
              disabled={busy}
              onClick={() => (direct ? tap(i + 1) : toggle(i + 1))}
            >
              <span>{label}</span>
              {q.descriptions[i] ? (
                <MarkdownView
                  variant="inline"
                  copy={false}
                  src={q.descriptions[i]}
                  class="muted card-option-note"
                />
              ) : null}
            </button>
          );
        })}
        {q.other ? (
          <div class="q-other">
            <input
              type="text"
              class="q-other-input"
              placeholder="Other…"
              aria-label="Other answer"
              maxLength={500}
              value={pick.other}
              disabled={busy}
              onInput={(e) =>
                update({
                  ...pick,
                  other: e.currentTarget.value,
                  otherOn: e.currentTarget.value.trim() !== "",
                  picked:
                    q.multiSelect || e.currentTarget.value.trim() === ""
                      ? pick.picked
                      : [],
                })
              }
            />
            {send}
          </div>
        ) : null}
      </div>
    </div>
  );
}

/** What the refused answer said, as plain text the engineer can paste into the terminal. */
const typedAnswer = (qs: CardQuestion[], picks: Pick[]) => {
  const lines = qs.map((q, i) =>
    answered(q, picks[i]) ? chosen(q, picks[i]) : "",
  );
  return qs.length === 1
    ? lines[0]
    : lines
        .map((l, i) => (l ? `Question ${i + 1}: ${l}` : ""))
        .filter(Boolean)
        .join("\n");
};

function Kept({ text }: { text: string }) {
  const [state, setState] = useState<"copied" | "select" | null>(null);
  const el = useRef<HTMLPreElement>(null);
  const copy = async () => {
    const outcome = await copyOutcome(text, navigator.clipboard);
    if (outcome === "select" && el.current) selectText(el.current);
    setState(outcome);
  };
  return (
    <div class="q-kept">
      <pre ref={el} class="q-kept-text">
        {text}
      </pre>
      <Button label="Copy answer" onClick={() => void copy()} />
      <span class="note" role="status">
        {state === "copied"
          ? "Copied."
          : state === "select"
            ? "Select the answer and copy it."
            : ""}
      </span>
    </div>
  );
}

/** A pending call: one question at a time, a review, then one request with every answer. */
function Answering({
  items,
  card,
  ship,
  crew,
  openTerminal,
}: {
  items: Item[];
  card: Extract<AnswerCard, { kind: "question" }>;
  ship: ShipAddress;
  crew?: string;
  openTerminal?: () => void;
}) {
  const views = questionCallView(items);
  const qs = card.questions;
  const dk = `${shipKey(ship)}|${crew ?? ""}|${card.reason}:${card.item}`;
  const [d, setD] = useState<Draft>(() => drafts.get(dk) ?? fresh(qs));
  const [busy, setBusy] = useState(false);
  // Which button sent, so only it spins while the card waits to go.
  const [from, setFrom] = useState("");
  // Set before the first re-render, so a double tap sends once.
  const sending = useRef(false);
  const commit = (n: Draft) => {
    drafts.set(dk, n);
    setD(n);
  };
  const shown = useRef(dk);
  useEffect(() => {
    if (shown.current === dk) return;
    shown.current = dk;
    sending.current = false;
    setBusy(false);
    setFrom("");
    setD(drafts.get(dk) ?? fresh(qs));
  }, [dk]);
  const { step, picks, refused } = d;
  const body = (ps = picks) => ({
    answers: qs.map((x, i) => ({
      options: ps[i].picked,
      ...(ps[i].otherOn && ps[i].other.trim()
        ? { other: ps[i].other.trim() }
        : {}),
    })),
  });
  const send = async (body: object, button = "") => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setFrom(button);
    // Above the relay's wait, so its station-named error arrives first.
    const res = await post(
      "POST",
      `${shipUrl(ship, crew)}/answer`,
      { card: "question", reason: card.reason, item: card.item, ...body },
      undefined,
      { timeoutMs: otherStation(ship) ? SLOW_TIMEOUT_MS + 30_000 : SLOW_TIMEOUT_MS },
    );
    if (res.ok) {
      drafts.delete(dk);
      return;
    }
    sending.current = false;
    setBusy(false);
    setFrom("");
    commit({ ...(drafts.get(dk) ?? d), step: 0, refused: res.error });
  };
  const updatePick = (i: number) => (p: Pick) =>
    commit({ ...d, picks: picks.map((x, j) => (j === i ? p : x)) });
  const sendAll = (
    <Button
      label="Send answers"
      busy={from === "resend"}
      disabled={busy || !qs.every((q, i) => answered(q, picks[i]))}
      pending={["ship", shipKey(ship), "answer-send", crew ?? ""]}
      onClick={() => send(body(), "resend")}
    />
  );
  // After a refusal every question is on one editable form, so a pick can be fixed and the answer sent again.
  if (refused) {
    return (
      <div class="convo-card q-card q-refused">
        <p class="muted q-note" role="alert">
          {refused}
        </p>
        <Kept text={typedAnswer(qs, picks)} />
        {qs.map((q, i) =>
          views[i] ? (
            <QuestionBlock
              key={i}
              q={q}
              view={views[i]}
              pick={picks[i]}
              busy={busy}
              direct={false}
              update={updatePick(i)}
              tap={() => undefined}
            />
          ) : null,
        )}
        <Actions class="card-actions">
          {sendAll}
          {openTerminal ? (
            <Button label="Open terminal" onClick={openTerminal} />
          ) : null}
        </Actions>
      </div>
    );
  }
  // After the last question the card shows what will be sent, as Claude's own review screen does, so Submit is a confirmation.
  if (step === qs.length) {
    return (
      <div class="convo-card q-card">
        <p class="q-review-title">Review your answers</p>
        <ul class="q-review">
          {qs.map((x, i) => (
            <li key={i}>
              <MarkdownView variant="inline" src={x.text} class="q-review-q" />
              <span class="q-review-a">{`→ ${chosen(x, picks[i])}`}</span>
            </li>
          ))}
        </ul>
        <Actions class="card-actions">
          <Button
            label="Back"
            onClick={() => commit({ ...d, step: step - 1 })}
          />
          <Button
            label="Submit answers"
            busy={from === "submit"}
            pending={["ship", shipKey(ship), "answer-submit", crew ?? ""]}
            onClick={() => send(body(), "submit")}
          />
        </Actions>
      </div>
    );
  }
  const q = qs[step];
  const view = views[step];
  const pick = picks[step];
  if (!q || !view || !pick) return null;
  // One single-choice question answers on the tap of its option, as the old card did.
  const direct = qs.length === 1 && !q.multiSelect;
  const ready = answered(q, pick);
  return (
    <div class="convo-card q-card">
      {qs.length > 1 ? (
        <p class="muted q-step">{`Question ${step + 1} of ${qs.length}`}</p>
      ) : null}
      <QuestionBlock
        q={q}
        view={view}
        pick={pick}
        busy={busy}
        direct={direct}
        update={updatePick(step)}
        tap={(n) => {
          // The pick is kept before sending so a refusal shows it.
          commit({
            ...d,
            picks: picks.map((x, j) =>
              j === step ? { ...blank(), picked: [n] } : x,
            ),
          });
          void send({ option: n });
        }}
        send={
          direct ? (
            <Button
              label="Send"
              busy={from === "send"}
              disabled={busy || !ready}
              pending={["ship", shipKey(ship), "answer-send", crew ?? ""]}
              onClick={() => send(body(), "send")}
            />
          ) : undefined
        }
      />
      {!direct ? (
        <Actions class="card-actions">
          {step > 0 ? (
            <Button
              label="Back"
              disabled={busy}
              onClick={() => commit({ ...d, step: step - 1 })}
            />
          ) : null}
          <Button
            label="Next"
            disabled={busy || !ready}
            onClick={() => commit({ ...d, step: step + 1 })}
          />
        </Actions>
      ) : null}
    </div>
  );
}

function Record({
  views,
  note,
  openTerminal,
}: {
  views: QuestionView[];
  note?: string;
  openTerminal?: () => void;
}) {
  return (
    <div class="convo-card q-card q-record">
      {views.map((v) => (
        <ReadOnlyQuestion key={v.id} view={v} />
      ))}
      {note ? (
        <div class="card-actions">
          <p class="muted q-note" role="alert">
            {note}
          </p>
          {openTerminal ? (
            <Button label="Open terminal" onClick={openTerminal} />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/** A question call in the transcript: the card that answers it while the pane asks, else the read-only record. */
export function QuestionCall({
  items,
  card,
  ship,
  crew,
  openTerminal,
}: {
  items: Item[];
  card: AnswerCard;
  ship: ShipAddress;
  crew?: string;
  openTerminal?: () => void;
}) {
  if (card.kind === "question" && card.item === items[0].id)
    return (
      <Answering
        items={items}
        card={card}
        ship={ship}
        crew={crew}
        openTerminal={openTerminal}
      />
    );
  return <Record views={questionCallView(items)} openTerminal={openTerminal} />;
}
