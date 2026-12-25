package com.sfpanel.android;

import java.net.URI;
import java.net.URISyntaxException;
import java.util.Locale;

/** Only a server origin is accepted: the SPA uses absolute /api and /ws paths. */
public final class ServerAddress {
    /** Where a panel listens unless its owner has said otherwise. */
    private static final int PANEL_PORT = 3628;

    private ServerAddress() {}

    /**
     * What somebody typed or copied out of a browser. The page behind the
     * address is dropped, and a machine of the house, an IPv4 address, a name
     * without a dot or one in .local, is asked at the panel's own port when no
     * port and no scheme were given. A name on the internet is not: that one is
     * a proxy, on 443. Anything else is normalize's to refuse.
     */
    public static String fromInput(String input) {
        if (input == null) throw new IllegalArgumentException();
        String value = input.trim();
        boolean bare = !value.contains("://");
        int host = bare ? 0 : value.indexOf("://") + 3;
        int page = value.indexOf('/', host);
        if (page >= 0) value = value.substring(0, page);
        String origin = normalize(value);
        try {
            URI uri = new URI(origin);
            return bare && uri.getPort() == -1 && !value.matches(".*:\\d+") && isLocal(uri.getHost()) ? origin + ":" + PANEL_PORT : origin;
        } catch (URISyntaxException e) {
            throw new IllegalArgumentException("Invalid server address", e);
        }
    }

    private static boolean isLocal(String host) {
        return host.matches("\\d{1,3}(\\.\\d{1,3}){3}") || host.endsWith(".local") || (!host.contains(".") && !host.startsWith("["));
    }

    public static String normalize(String input) {
        if (input == null || input.trim().isEmpty()) throw new IllegalArgumentException();
        String value = input.trim();
        if (!value.contains("://")) value = "https://" + value;
        try {
            URI uri = new URI(value);
            String scheme = uri.getScheme().toLowerCase(Locale.ROOT);
            if ((!scheme.equals("https") && !scheme.equals("http"))
                    || uri.getHost() == null || uri.getRawUserInfo() != null
                    || uri.getRawQuery() != null || uri.getRawFragment() != null
                    || (uri.getRawPath() != null && !uri.getRawPath().matches("/*"))
                    || uri.getPort() < -1 || uri.getPort() == 0 || uri.getPort() > 65535
                    || uri.getRawAuthority().endsWith(":")) throw new IllegalArgumentException();
            int port = uri.getPort();
            if ((scheme.equals("https") && port == 443) || (scheme.equals("http") && port == 80)) port = -1;
            return new URI(scheme, null, uri.getHost().toLowerCase(Locale.ROOT), port, null, null, null).toASCIIString();
        } catch (URISyntaxException e) {
            throw new IllegalArgumentException("Invalid server address", e);
        }
    }

    public static boolean sameOrigin(String server, String target) {
        if (server == null || target == null) return false;
        try {
            URI uri = new URI(target);
            if (uri.getRawUserInfo() != null || uri.getHost() == null) return false;
            return server.equals(normalize(new URI(uri.getScheme(), null, uri.getHost(),
                    uri.getPort(), null, null, null).toString()));
        } catch (IllegalArgumentException | URISyntaxException e) {
            return false;
        }
    }

    public static boolean isWebLink(String target) {
        try {
            URI uri = new URI(target);
            return uri.getHost() != null && uri.getRawUserInfo() == null
                    && ("https".equalsIgnoreCase(uri.getScheme()) || "http".equalsIgnoreCase(uri.getScheme()));
        } catch (URISyntaxException | NullPointerException e) {
            return false;
        }
    }
}
