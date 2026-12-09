import { Button } from './Button';
import { Icon } from './Icon';
import type { ReviewOrder } from './inboxOrder';

/** The small sort icon on a list's title line: its label names the list and the order it shows now. */
export function OrderToggle({ label, order, onClick }: { label: string; order: ReviewOrder; onClick: () => void }) {
  const name = `${label}: ${order} first`;
  return (
    <Button icon variant="quiet" class="order-toggle" label={name} title={name} onClick={onClick}>
      <Icon name={order === 'newest' ? 'sort-newest' : 'sort-oldest'} size={16} />
    </Button>
  );
}
