package com.sfpanel.android;

/** The page a connection opens on, and the way back to it when somebody has signed in. */
final class StartPage {
    /**
     * The panel's own first page. Every panel leads this address there: from
     * 0.109.0 on to its Home, an older one to its dashboard. So the app asks no
     * version, and one choice holds for all saved servers.
     */
    static final String HOME = "/";
    static final String TERMINAL = "/terminal";
    static final String DASHBOARD = "/dashboard";

    private StartPage() {}

    /** What was saved, null for somebody who never chose. A page saved before v0.76.0 can still be /ai, which is the terminal. */
    static String of(String saved) {
        if (saved == null) return HOME;
        return "/ai".equals(saved) ? TERMINAL : saved;
    }

    /** Follows the addresses of one connection to see a sign-in end. One per connection: a sign-in left half-way is not the next server's. */
    static final class SignIn {
        private boolean under;

        /** True for the first address after the sign-in's own pages. */
        boolean ends(String path) {
            if ("/login".equals(path) || "/setup".equals(path)) {
                under = true;
                return false;
            }
            boolean ended = under;
            under = false;
            return ended;
        }
    }

    /**
     * Where to go once a sign-in has ended at the page {@code at}: null to stay.
     * The panel leads to its own first page by itself, and from 0.109.0 on back
     * to the page that asked for the sign-in, which is mostly the start page.
     */
    static String afterSignIn(String start, String at) {
        return HOME.equals(start) || start.equals(at) ? null : start;
    }
}
