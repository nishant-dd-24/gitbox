# UI/FRONTEND DESIGN RULES (apply to every UI task)

## 0. Premise
Your default output converges on the statistical mean of tutorial/template UIs. That mean is the failure condition. Every visual decision must be explicit, justified by the product's purpose and audience, and recorded as a token. Never accept a framework or component-library default without choosing it on purpose.

## 1. Before writing code
Produce a ≤15-line design brief and keep it in the repo (DESIGN.md):
- Product purpose, primary user, primary task per screen.
- Aesthetic direction in concrete terms (e.g. "dense editorial, warm paper background, ink-black text, one vermilion accent"), not adjectives like "modern/clean/minimal".
- Font pairing (display + body), palette, radius, spacing scale, motion rules.
- If I gave references (screenshots, URLs, existing app), extract their actual values and match them. If not, state your assumptions in the brief and proceed.
Then define all of it as CSS variables / theme tokens first. Components may only consume tokens; no raw hex, px or font names inside components.

## 2. Banned unless the brief explicitly justifies them
Typography: Inter/Roboto/Open Sans/Arial/system-ui as the unchosen default; one typeface and one weight for everything; monospace used only to look "technical"; decorative uppercase micro-labels above headings.
Color: purple/indigo-to-blue gradients; Tailwind indigo-500/violet-600 as the default accent; cyan or neon on near-black; gradient text; pure #000/#fff with no tint; gray text on colored backgrounds; glow/aurora backgrounds; more than one accent hue.
Layout: hero -> three equal icon cards -> testimonials -> CTA -> footer as the default page; everything centered; every block wrapped in a card; cards inside cards; identical padding everywhere; 100vh hero by default.
Details: glassmorphism/blur without functional purpose; uniform large radius plus default shadow on every surface; one-sided thick colored border accents; emoji as icons; icon-above-every-heading; decorative sparklines/charts; "New / Beta / Live" pill badges; fake telemetry, pulsing status dots, fabricated metrics or testimonials.
Motion: bounce/elastic easing; animating width/height/margin/padding (use transform and opacity); scattered micro-interactions on every element.
Copy: "Submit", "OK", "Click here"; headings followed by an intro that restates the heading; "Something went wrong"; marketing filler ("seamless", "supercharge", "next-generation"); build instructions or prompt text leaking into UI strings.

## 3. Required replacements
- Hierarchy: one clear primary action per screen; secondary/tertiary actions visually subordinate. Type scale with ≥3 distinct size/weight steps. Use whitespace and alignment before borders and boxes.
- Surfaces: introduce a container only when it groups related content or signals interactivity. Prefer dividers, spacing and background tone shifts over nested boxes.
- Color: neutrals tinted toward the brand hue; one accent for interactive emphasis; semantic colors (success/warn/error) used only for state. All text >= WCAG AA contrast (4.5:1 body, 3:1 large).
- Type: pick a deliberate pairing; set line-length 45-75ch for prose; tabular numerals for data.
- Layout: choose structure from the content (table, list, split pane, timeline, form), not from a template. Vary section rhythm.
- Motion: one orchestrated entrance/transition per view at most, 150-300ms, ease-out; respect prefers-reduced-motion.
- Copy: verb + object button labels ("Save invoice"); errors state what happened, why, and how to fix it; empty states give the next action.

## 4. Realism requirements
- Use realistic content: long names, 0/1/many items, truncation, 500-character strings, RTL/locale-formatted numbers and dates (INR, DD/MM/YYYY where relevant). No lorem ipsum, no "John Doe".
- Implement every state: default, hover, focus-visible, active, disabled, loading (skeleton, not spinner-only), empty, error, success.
- Responsive from 360px up; design mobile layouts deliberately, never hide core functions.
- Semantic HTML, keyboard navigation, visible focus rings, labels on every input, alt text.

## 5. Verification (mandatory before reporting done)
1. Render the UI and screenshot at 360px, 768px, 1440px (Playwright or equivalent). Read the screenshots.
2. Audit against Section 2 line by line. List each violation found and fix it.
3. Grep the code for raw hex/px/font-family outside the token file; move them into tokens.
4. Test with the extreme-content cases from Section 4.
5. Report: design direction chosen, fonts/palette used, which banned patterns you detected and removed, anything you could not verify.

If a requirement here conflicts with an existing design system in the repo, the existing system wins; apply these rules to everything it does not specify.
