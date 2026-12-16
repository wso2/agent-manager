/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useEffect, useState } from 'react';

const QUERY = '(prefers-reduced-motion: reduce)';
const TICK_MS = 100;

const prefersReducedMotion = () =>
  typeof window !== 'undefined' && !!window.matchMedia?.(QUERY)?.matches;

/** Whether the viewer asks for reduced motion, kept current while mounted. */
function usePrefersReducedMotion() {
  const [reduce, setReduce] = useState(prefersReducedMotion);
  useEffect(() => {
    const media = typeof window !== 'undefined' ? window.matchMedia?.(QUERY) : undefined;
    if (!media?.addEventListener) return undefined;
    const onChange = () => setReduce(media.matches);
    media.addEventListener('change', onChange);
    return () => media.removeEventListener('change', onChange);
  }, []);
  return reduce;
}

/**
 * A looping clock in 100ms ticks for the empty-state animations. Under reduced motion it
 * stops at `rest` (the finished frame), including when the preference changes mid-loop.
 */
export function useLoopClock(end: number, rest: number, resetKey?: unknown) {
  const reduce = usePrefersReducedMotion();
  const [clock, setClock] = useState({ t: reduce ? rest : 0, loop: 0 });

  useEffect(() => {
    if (reduce) {
      setClock({ t: rest, loop: 0 });
      return undefined;
    }
    setClock({ t: 0, loop: 0 });
    const id = setInterval(
      () =>
        setClock((c) =>
          c.t + 1 >= end ? { t: 0, loop: c.loop + 1 } : { ...c, t: c.t + 1 }
        ),
      TICK_MS
    );
    return () => clearInterval(id);
  }, [reduce, end, rest, resetKey]);

  return clock;
}

/** Root style that zeroes every transition inside the animation under reduced motion. */
export const reducedMotionSx = {
  '@media (prefers-reduced-motion: reduce)': {
    '&, & *': { transition: 'none !important', animation: 'none !important' },
  },
};
