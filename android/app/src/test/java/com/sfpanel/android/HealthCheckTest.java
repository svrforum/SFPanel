package com.sfpanel.android;

import org.junit.Test;
import static org.junit.Assert.*;

public class HealthCheckTest {
    private static final String GO = "Client sent an HTTP request to an HTTPS server.\n";

    @Test public void aPanelOnHttpsAskedOverHttpIsNamedAsThat() {
        assertEquals(R.string.panel_is_https, HealthCheck.refusal("http://192.0.2.10:3628", 400, null, GO));
        assertEquals(R.string.panel_is_https, HealthCheck.refusal("http://192.0.2.10:3628", 308, "https://192.0.2.10:3628/api/v1/health", ""));
    }

    @Test public void nothingElseIsTakenForIt() {
        assertEquals(R.string.not_sfpanel, HealthCheck.refusal("http://192.0.2.10:3628", 400, null, "Bad Request"));
        assertEquals(R.string.not_sfpanel, HealthCheck.refusal("http://192.0.2.10", 302, "http://192.0.2.10/login", ""));
        assertEquals(R.string.not_sfpanel, HealthCheck.refusal("https://192.0.2.10", 302, "https://elsewhere.example.com/", ""));
        assertEquals(R.string.not_sfpanel, HealthCheck.refusal("https://192.0.2.10", 404, null, ""));
    }

    @Test public void aPanelThatIsStillStartingIsNotAWrongAddress() {
        assertEquals(R.string.panel_not_ready, HealthCheck.refusal("https://192.0.2.10:3628", 503, null, ""));
    }
}
