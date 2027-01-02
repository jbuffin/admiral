import { MarkdownView } from './MarkdownView';
import type { MissionFields } from './missions';

export function MissionFacts({ m }: { m: MissionFields }) {
  const facts: [string, string][] = [
    ['Pick me when', m['pick-me-when']],
    ['Source of truth', m['source-of-truth']],
    ['Task force', m['task-force'].join(', ')],
    ['Builder', m.builder],
    ['Checker', m.checker],
    ['Stop rule', m['stop-rule']],
    ['Delivery', m.delivery],
  ];
  return (
    <dl class="crew-facts">
      {facts.map(([term, value]) => (
        <>
          <dt key={term}>{term}</dt>
          <dd>{value}</dd>
        </>
      ))}
      <dt>Procedure</dt>
      <dd>
        <MarkdownView src={m.procedure} class="crew-instructions" />
      </dd>
    </dl>
  );
}
