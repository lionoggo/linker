# Overview page

The Overview page (the home page) of the desktop app and the LAN web UI is a set of cards that
people arrange themselves. This page says how that works for users and how
to add a card.

## Arranging the home page

Press **Customize** at the top right of Overview. While arranging:

- drag a card by its bar to move it, or use the up and down arrows;
- pick its width: one third, two thirds or the full row of the page's three
  columns (on a phone-width window every card takes the full width);
- remove it with the cross, and bring cards back with **Add a card**;
- **Restore default** goes back to the page Linker ships with.

Nothing is saved until **Done**; **Cancel** or Escape leaves the page as it
was. A card that has nothing to show right now (no plan reported by a
subscription, lines not located yet) stays out of the page until it has; while
arranging it shows with a note.

The layout is a preference of this computer, kept by Linker in `state.json`
(not in the profile): the app window and the LAN web UI show the same page,
and a window picks up a change from another one when it comes back to the
front. Agents and scripts can read and set it too: `linker settings show`,
`linker settings set --home-layout '{"cards":[{"id":"connection","size":"full"}]}'`,
`linker settings set --home-layout-reset`, MCP `get_settings` /
`set_settings` (`home_layout`, `home_layout_reset`). See
[HTTP API](api.md) (`home_layout`).

| Card | id | Widths |
| --- | --- | --- |
| Connection: on or off, line, live speed | `connection` | full, two thirds, third |
| Line in use | `location` | third, two thirds, full |
| Mode (Rule, Global, Direct) and enhanced mode | `mode` | third, two thirds, full |
| Network check | `netcheck` | third, two thirds, full |
| At a glance: subscriptions, lines, countries, requests | `overview` | full, two thirds, third |
| Plan usage | `plan` | full, two thirds, third |
| Countries | `countries` | full, two thirds, third |
| Fastest lines (fills the height left) | `fastest` | full, two thirds, third |
| Performance: memory and CPU of Linker's processes, memory over the last hour, core restarts (not on the default page) | `performance` | third, two thirds, full |

The performance card adds up the memory the system counts for Linker's own
processes: the app (or the daemon) and, while enhanced mode runs the core
there, the Linker Helper. On macOS the figure is the one Activity Monitor shows.
The web view that draws the window belongs to the system (WebKit on macOS,
WebView2 on Windows) and is not counted. CPU is the share of one processor over
the last few seconds. Linker samples memory every 10 seconds whether the card
is shown or not, so the curve covers the last hour.

The card turns amber with a note when memory looks wrong: above 1 GB, or
rising for half an hour without the core being restarted (a leak is the usual
reason; restarting Linker gives the memory back). Linker also sends a
notification then, at most once an hour; turn it off under Settings,
Notifications, **Performance**.

**Core restarts** says how long the latest start of the proxy core took, and
on a wider card the average and longest of the latest ones. Most changes to
rules, lines or modes restart the core: while it restarts, open connections
end and new ones wait, so this is how long such a change cuts the network.

The same figures come from `linker performance show` (`--history` for the
hour of memory) and `GET /v1/performance`.

The first width is the card's default. Ids Linker does not know (written by a
newer Linker, or a card that was retired) are skipped, so an older and a newer
app can share one layout.

## Adding a card

Everything lives in `web/src/home`:

| File | What it is |
| --- | --- |
| `types.ts` | `HomeCardDef`, the interface every card implements |
| `registry.ts` | `CARDS`, every card, and `DEFAULT_LAYOUT` |
| `layout.ts` | pure layout functions: normalising a saved layout, packing rows, edits, `checkRegistry` |
| `kit.tsx` | what cards share: `CardHeader`, `useCardEmpty`, `useHomeEnv`, `useSubscriptions` |
| `CardSlot.tsx`, `HomeGrid.tsx` | the frame, the grid, arranging and the card picker |
| `cards/*.tsx` | one file per card |

A new card is three steps:

1. Write `web/src/home/cards/<Name>.tsx`. The component draws only its
   content; the frame (card look, width, edit bar, error note) is the page's.
   It reads data from `useApp()` (status, traffic, delays, regions) or its own
   API calls, and gets `size` (its width) and `editing` (the page is being
   arranged: show content, start nothing) as props. When it has nothing to
   show, call `useCardEmpty(true)` and render `null`.

   ```tsx
   function Example({ size }: CardProps) {
     const { status } = useApp();
     const { t } = useT();
     return <CardHeader>{t("homecard.example")}</CardHeader>;
   }

   export const exampleCard: HomeCardDef = {
     id: "example",                    // stable: it is saved in layouts
     title: "homecard.example",
     summary: "homecard.example.summary",
     icon: Sparkles,
     sizes: ["third", "full"],         // the first is the default
     available: (ctx) => !ctx.server,  // optional: not offered here
     Component: Example,
   };
   ```

2. Add it to `CARDS` in `registry.ts`. Decide whether it is on the default
   page: add it to `DEFAULT_LAYOUT`, or to `optional` in `registry.test.ts`
   (then it is only found through **Add a card**).
3. Add `homecard.<id>` and `homecard.<id>.summary` to the three dictionaries
   in `web/src/i18n.tsx` (English, Simplified and Traditional Chinese).

Optional fields: `fill` (the card's row takes the height left over, for lists
that show as many rows as fit), `frameClass` (padding other than `p-4`).

## Checking a card

- `cd web && npm test` runs `layout.test.ts` and `registry.test.ts`: the id
  rules the daemon enforces, unique ids, sizes, texts named after the id, the
  default layout. `npm run typecheck` catches a missing text in a dictionary.
- `make ui-smoke` puts every card the picker offers on the page in both window
  widths, fails when one shows its error note, the page reports an error or
  scrolls sideways, and keeps a screenshot of each card
  (`screenshots/home-card-<id>-<width>.png`) for review. A new card is covered
  without changes to the script.
- Look at it in the app with `make preview-app` ("Linker Preview": its own
  data, port and name) rather than the installed Linker.
