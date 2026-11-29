import { messageTime } from './chat';

export function MessageTime({ at }: { at: string | undefined }) {
  const text = messageTime(at);
  return text ? <time class="msg-time" dateTime={at}>{text}</time> : null;
}
