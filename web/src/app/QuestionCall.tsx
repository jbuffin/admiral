import type { ComponentChildren as ReactNode } from "preact";
import { signal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";
import { call as post, relayBudget, shipUrl, SLOW_TIMEOUT_MS, type CardField, type Item } from "./api";
import type { AnswerCard, CardQuestion } from "./answerCard";
import { Actions, Button } from "./Button";
import { MarkdownView } from "./MarkdownView";
import { copyOutcome } from "./remoteTailscale";
import { selectText } from "./selectText";
import { questionCallView, type QuestionView } from "./questionView";
import { shipKey, type ShipAddress } from "./shipAddress";
import { relayReason } from "./stations";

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
  /** Why a tap that would send cannot. */
  off?: string;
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
  off,
}: BlockProps) {
  const [said, setSaid] = useState(false);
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
              aria-disabled={off ? true : undefined}
              onClick={() =>
                off ? setSaid(true) : direct ? tap(i + 1) : toggle(i + 1)
              }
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
        {off && said ? (
          <p role="tooltip" class="menu-tip">
            {off}
          </p>
        ) : null}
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
      <Button local label="Copy answer" onClick={() => void copy()} />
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
  const reason = relayReason(ship.station);
  const dk = `${shipKey(ship)}|${crew ?? ""}|${card.reason}:${card.item}`;
  const [d, setD] = useState<Draft>(() => drafts.get(dk) ?? fresh(qs));
  const [busy, setBusy] = useState(false);
  // Copilot's server can say the question left the card; Claude's never does.
  const [left, setLeft] = useState<{ answered: boolean; why: string } | null>(null);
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
    // Read again: a tap on an option has just kept its pick.
    const now = () => drafts.get(dk) ?? d;
    const res = await post(
      "POST",
      `${shipUrl(ship, crew)}/answer`,
      { card: "question", reason: card.reason, item: card.item, ...body },
      undefined,
      relayBudget(ship, { timeoutMs: SLOW_TIMEOUT_MS }),
    );
    if (res.ok) {
      drafts.delete(dk);
      return;
    }
    if (res.code === "answered_in_terminal" || res.code === "answer_in_terminal") {
      drafts.delete(dk);
      setLeft({ answered: res.code === "answered_in_terminal", why: res.error });
      return;
    }
    sending.current = false;
    setBusy(false);
    setFrom("");
    commit({ ...now(), step: 0, refused: res.error });
  };
  const updatePick = (i: number) => (p: Pick) =>
    commit({ ...d, picks: picks.map((x, j) => (j === i ? p : x)) });
  const sendAll = (
    <Button
      label="Send answers"
      reason={reason}
      busy={from === "resend"}
      disabled={busy || !qs.every((q, i) => answered(q, picks[i]))}
      pending={["ship", shipKey(ship), "answer-send", crew ?? ""]}
      onClick={() => send(body(), "resend")}
    />
  );
  if (left)
    return (
      <Record
        views={views}
        {...(left.answered ? { answeredInTerminal: true } : { note: left.why })}
        openTerminal={openTerminal}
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
            <Button local label="Open terminal" onClick={openTerminal} />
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
            local
            label="Back"
            onClick={() => commit({ ...d, step: step - 1 })}
          />
          <Button
            label="Submit answers"
            reason={reason}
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
        off={direct ? reason : undefined}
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
              reason={reason}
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
              local
              label="Back"
              disabled={busy}
              onClick={() => commit({ ...d, step: step - 1 })}
            />
          ) : null}
          <Button
            local
            label="Next"
            disabled={busy || !ready}
            onClick={() => commit({ ...d, step: step + 1 })}
          />
        </Actions>
      ) : null}
    </div>
  );
}

/** What a form field holds: the raw values picked (a boolean's is "true" or "false") and its one free-text box (Other, a text or a number). */
interface Value {
  picks: string[];
  text: string;
}
interface FormDraft {
  values: Record<string, Value>;
  refused: string;
}
const formDrafts = new Map<string, FormDraft>();
// Sends in flight by draft key, so a card that remounts mid-send stays busy and cannot send twice.
const sendingForms = signal<readonly string[]>([]);
const setSending = (dk: string, on: boolean) => {
  const has = sendingForms.peek().includes(dk);
  if (on === has) return;
  sendingForms.value = on ? [...sendingForms.peek(), dk] : sendingForms.peek().filter((k) => k !== dk);
};

const NUMBER = /^[+-]?(\d+\.?\d*|\.\d+)(e[+-]?\d+)?$/i;
const isChoice = (f: CardField) => f.kind === "choice" || f.kind === "choices";
const empty = (f: CardField, v: Value) =>
  f.kind === "boolean" ? v.picks.length === 0 : v.picks.length === 0 && v.text.trim() === "";
// A number the browser would round, or send as null, is refused rather than posted as another number.
const validNumber = (f: CardField, t: string) => {
  const n = Number(t);
  if (!NUMBER.test(t.trim()) || !Number.isFinite(n)) return false;
  return f.integer || /^[+-]?\d+$/.test(t.trim()) ? Number.isSafeInteger(n) : true;
};
const valid = (f: CardField, v: Value) =>
  f.kind === "number"
    ? validNumber(f, v.text)
    : f.kind === "unknown"
      ? false
      : !empty(f, v);
// An optional field left empty is not sent; a required one must be valid.
const fieldOk = (f: CardField, v: Value) =>
  empty(f, v) ? !f.required : valid(f, v);

const answerOf = (f: CardField, v: Value): unknown => {
  const other = v.text.trim();
  switch (f.kind) {
    case "choice":
      return other || v.picks[0];
    case "choices":
      return other ? [...v.picks, other] : v.picks;
    case "boolean":
      return v.picks[0] === "true";
    case "number":
      return Number(v.text);
    default:
      return v.text;
  }
};

// The agent writes titles, names and labels, and the copied text may land in a shell: keep each on one plain line.
const flat = (t: string) => t.replace(/[\p{Cc}\p{Cf}\s]+/gu, " ").trim();

const labelOf = (f: CardField, value: string) =>
  f.kind === "boolean"
    ? value === "true"
      ? "Yes"
      : "No"
    : flat(f.choices?.find((c) => c.value === value)?.label ?? "") || value;

/** What the refused answer said, as plain text the engineer can paste into the terminal. */
const formAnswerText = (fields: CardField[], values: Record<string, Value>) =>
  fields
    .filter((f) => !empty(f, values[f.name]))
    .map((f) => {
      const v = values[f.name];
      const other = v.text.trim();
      const shown =
        f.kind === "number" || f.kind === "text"
          ? f.kind === "number"
            ? other
            : v.text
          : f.kind === "boolean"
            ? labelOf(f, v.picks[0])
            : [...v.picks.map((x) => labelOf(f, x)), ...(other ? [other] : [])].join(", ");
      return `${flat(f.title ?? f.name)}: ${shown}`;
    })
    .join("\n");

const blankValues = (fields: CardField[]) =>
  Object.fromEntries(fields.map((f) => [f.name, { picks: [], text: "" }]));

function FieldControl({
  f,
  v,
  busy,
  update,
}: {
  f: CardField;
  v: Value;
  busy: boolean;
  update: (v: Value) => void;
}) {
  const name = f.title ?? f.name;
  if (f.kind === "text")
    return (
      <textarea
        class="q-text-input"
        aria-label={name}
        rows={3}
        maxLength={4000}
        value={v.text}
        disabled={busy}
        onInput={(e) => update({ ...v, text: e.currentTarget.value })}
      />
    );
  if (f.kind === "number")
    return (
      <input
        type="text"
        inputMode={f.integer ? "numeric" : "decimal"}
        class="q-other-input"
        aria-label={name}
        value={v.text}
        disabled={busy}
        onInput={(e) => update({ ...v, text: e.currentTarget.value })}
      />
    );
  const several = f.kind === "choices";
  const options =
    f.kind === "boolean"
      ? [
          { value: "true", label: "Yes" },
          { value: "false", label: "No" },
        ]
      : (f.choices ?? []);
  const toggle = (value: string) =>
    several
      ? update({
          ...v,
          picks: v.picks.includes(value)
            ? v.picks.filter((x) => x !== value)
            : [...v.picks, value],
        })
      : update({ picks: v.picks[0] === value && f.kind === "boolean" ? [] : [value], text: "" });
  return (
    <div
      class="q-options"
      role={several ? "group" : "radiogroup"}
      aria-label={name}
    >
      {options.map((o) => {
        const on = v.picks.includes(o.value);
        return (
          <button
            key={o.value}
            type="button"
            class={`card-option${on ? " on" : ""}`}
            role={several ? "checkbox" : "radio"}
            aria-checked={on}
            disabled={busy}
            onClick={() => toggle(o.value)}
          >
            <span>{o.label}</span>
          </button>
        );
      })}
      {isChoice(f) ? (
        <div class="q-other">
          <input
            type="text"
            class="q-other-input"
            placeholder="Other…"
            aria-label="Other answer"
            maxLength={500}
            value={v.text}
            disabled={busy}
            onInput={(e) =>
              update({
                text: e.currentTarget.value,
                picks:
                  several || e.currentTarget.value.trim() === "" ? v.picks : [],
              })
            }
          />
        </div>
      ) : null}
    </div>
  );
}

/** A pending Copilot form: the message once, every field on one page, then one request with the whole answer. */
function FormAnswering({
  card,
  ship,
  crew,
  openTerminal,
}: {
  card: Extract<AnswerCard, { kind: "form" }>;
  ship: ShipAddress;
  crew?: string;
  openTerminal?: () => void;
}) {
  const dk = `${shipKey(ship)}|${crew ?? ""}|${card.reason}:${card.item}`;
  const fresh = (): FormDraft => ({
    values: blankValues(card.fields),
    refused: "",
  });
  const [d, setD] = useState<FormDraft>(() => formDrafts.get(dk) ?? fresh());
  const busy = sendingForms.value.includes(dk);
  // How the server said the question left the card: answered at the terminal, or not answerable from here.
  const [left, setLeft] = useState<{ answered: boolean; why: string } | null>(
    null,
  );
  const commit = (n: FormDraft) => {
    formDrafts.set(dk, n);
    setD(n);
  };
  const { values, refused } = d;
  const ready = card.fields.every((f) => fieldOk(f, values[f.name]));
  const send = async () => {
    if (sendingForms.peek().includes(dk)) return;
    setSending(dk, true);
    const fields = Object.fromEntries(
      card.fields
        .filter((f) => !empty(f, values[f.name]))
        .map((f) => [f.name, answerOf(f, values[f.name])]),
    );
    const res = await post(
      "POST",
      `${shipUrl(ship, crew)}/answer`,
      { card: "question", reason: card.reason, item: card.item, fields },
      undefined,
      relayBudget(ship, { timeoutMs: SLOW_TIMEOUT_MS }),
    );
    // A sent answer stays busy until the card goes: the question is still pending until the next read.
    if (res.ok) {
      formDrafts.delete(dk);
      return;
    }
    setSending(dk, false);
    if (res.code === "answered_in_terminal" || res.code === "answer_in_terminal") {
      formDrafts.delete(dk);
      setLeft({ answered: res.code === "answered_in_terminal", why: res.error });
      return;
    }
    commit({ ...(formDrafts.get(dk) ?? d), refused: res.error });
  };
  if (left?.answered)
    return (
      <div class="convo-card q-card q-record">
        <MarkdownView variant="restricted" src={card.text} class="q-text" />
        <p class="muted q-note" role="status">
          Answered in the terminal
        </p>
      </div>
    );
  if (left)
    return (
      <FormRecord
        text={card.text}
        fields={card.fields}
        note={left.why}
        openTerminal={openTerminal}
      />
    );
  return (
    <div class={`convo-card q-card${refused ? " q-refused" : ""}`}>
      {refused ? (
        <>
          <p class="muted q-note" role="alert">
            {refused}
          </p>
          <Kept text={formAnswerText(card.fields, values)} />
        </>
      ) : null}
      <MarkdownView variant="restricted" src={card.text} class="q-text" />
      {card.fields.map((f) => (
        <div key={f.name} class="q-block">
          <span class="q-chip">{f.title ?? f.name}</span>
          <FieldControl
            f={f}
            v={values[f.name]}
            busy={busy}
            update={(v) =>
              commit({ ...d, values: { ...values, [f.name]: v } })
            }
          />
        </div>
      ))}
      <Actions class="card-actions">
        <Button
          label="Send"
          reason={relayReason(ship.station)}
          busy={busy}
          disabled={busy || !ready}
          onClick={() => void send()}
        />
        {refused && openTerminal ? (
          <Button local label="Open terminal" onClick={openTerminal} />
        ) : null}
      </Actions>
    </div>
  );
}

/** A form the card cannot take: its message and fields listed, and the one line saying why. */
function FormRecord({
  text,
  fields,
  note,
  openTerminal,
}: {
  text: string;
  fields: CardField[];
  note: string;
  openTerminal?: () => void;
}) {
  return (
    <div class="convo-card q-card q-record">
      <MarkdownView variant="restricted" src={text} class="q-text" />
      {fields.map((f) => (
        <div key={f.name} class="q-block">
          <span class="q-chip">{f.title ?? f.name}</span>
        </div>
      ))}
      <div class="card-actions">
        <p class="muted q-note" role="alert">
          {note}
        </p>
        {openTerminal ? (
          <Button local label="Open terminal" onClick={openTerminal} />
        ) : null}
      </div>
    </div>
  );
}

function Record({
  views,
  note,
  answeredInTerminal,
  openTerminal,
}: {
  views: QuestionView[];
  note?: string;
  answeredInTerminal?: boolean;
  openTerminal?: () => void;
}) {
  return (
    <div class="convo-card q-card q-record">
      {views.map((v) => (
        <ReadOnlyQuestion key={v.id} view={v} />
      ))}
      {answeredInTerminal ? (
        <p class="muted q-note" role="status">
          Answered in the terminal
        </p>
      ) : null}
      {note ? (
        <div class="card-actions">
          <p class="muted q-note" role="alert">
            {note}
          </p>
          {openTerminal ? (
            <Button local label="Open terminal" onClick={openTerminal} />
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
  const q = items[0].question;
  if (card.kind === "form" && card.item === items[0].id)
    return <FormAnswering key={`${shipKey(ship)}|${crew ?? ""}|${card.reason}:${card.item}`} card={card} ship={ship} crew={crew} openTerminal={openTerminal} />;
  const why = card.kind === "terminal" ? card.why : undefined;
  const unanswerable = why ? items.find((i) => i.question?.pending && i.question.unanswerable === why)?.question : undefined;
  if (unanswerable && why)
    return unanswerable.fields ? (
      <FormRecord text={unanswerable.text} fields={unanswerable.fields} note={why} openTerminal={openTerminal} />
    ) : (
      <Record views={questionCallView(items)} note={why} openTerminal={openTerminal} />
    );
  return <Closed items={items} ship={ship} crew={crew} openTerminal={openTerminal} />;
}

/** A call that is no longer asking: the read-only record, with a line when a form the engineer had started was answered in the terminal. */
function Closed({ items, ship, crew, openTerminal }: { items: Item[]; ship: ShipAddress; crew?: string; openTerminal?: () => void }) {
  const [elsewhere] = useState(() => {
    const first = items[0];
    if (first.question?.pending || !first.question?.fields) return false;
    const prefix = `${shipKey(ship)}|${crew ?? ""}|`;
    let found = false;
    for (const k of [...formDrafts.keys()])
      if (k.startsWith(prefix) && k.endsWith(`:${first.id}`)) {
        formDrafts.delete(k);
        found = true;
      }
    return found;
  });
  return <Record views={questionCallView(items)} answeredInTerminal={elsewhere} openTerminal={openTerminal} />;
}
