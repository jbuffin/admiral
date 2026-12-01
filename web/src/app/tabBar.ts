import { signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';

/** True while a message box that asked for it has focus; the phone shell hides its tab bar meanwhile. */
export const tabBarHidden = signal(false);

/** The callback for a message box's `onFocusChange`, only on the phone, which is the only layout with a bar. Opt-in, so a peek's box leaves the bar alone. */
export function useHideTabBar(phone: boolean) {
  useEffect(
    () => () => {
      tabBarHidden.value = false;
    },
    [],
  );
  return phone
    ? (focused: boolean) => {
        tabBarHidden.value = focused;
      }
    : undefined;
}
