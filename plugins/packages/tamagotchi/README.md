# Tamagotchi compact presentation prototype

This is an offline, data-only build candidate, not an installable manifest or a public plugin SDK. Build with Node.js 18+:

```sh
node build.mjs > widget-presentation.json
```

The build has no dependencies or imports from Core. Its deterministic JSON contains ordered finite selectors and fifteen compact pet drawing frames. It does not contain executable script, URLs, external resources, event handlers, arbitrary action targets, or raw SVG markup. A test-only reference projection compares the generated frame artwork and state flags with the currently shipped compact pet.

The proposed normalized input facts are connection state, latency, elapsed idle time (zero when no last message is known), aggregate high load, availability of a server version, and update comparison. The host would have to broker and authorize those facts separately. The artifact does not grant access to telemetry, implement a broker, or specify an approved runtime action contract.

The existing scared/noncompact legacy presentation, dynamic tooltip, monitor modal, styles and actual runtime integration are outside this prototype. The current compiled component remains authoritative until the generic renderer, bounded input schema, package identity and migration are separately reviewed and tested. Do not install this JSON as a plugin or enable an arbitrary SVG/HTML renderer to consume it.

## Experimental renderable variant

`node build.mjs --renderable > widget-presentation.json` emits the distinct
prototype/2 format. The original default output and digest remain unchanged.
The new format has generic axes and frame keys, and deliberately omits
package-controlled DOM test attributes. The bounded Web parser validates
closed shapes and finite selectors and the drawing component accepts only
parsed, frozen data. Neither is wired into the production Runtime or registry.
The browser test runner builds and serves this JSON after its test bundle
has been built, then compares the actual SVG DOM with the compact pet.
Motion and badge metadata are selected and tested but not rendered by the
drawing component. Package admission, signatures, telemetry authorization,
tooltip, actions and full feature migration remain out of scope.
