import { z } from "zod";

// The server's Content-Security-Policy forbids eval. Without this, Zod probes
// for it with `new Function` to compile faster object parsers; the probe is
// caught, but browsers still report it as a policy violation. The plain
// parsers are fast enough for this app.
z.config({ jitless: true });
