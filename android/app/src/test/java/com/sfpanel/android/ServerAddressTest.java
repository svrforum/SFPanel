package com.sfpanel.android;

import org.junit.Test;
import static org.junit.Assert.*;

public class ServerAddressTest {
    @Test public void canonicalOriginsKeepPortsAndIpv6() {
        assertEquals("https://panel.example.com:3628", ServerAddress.normalize(" panel.example.com:3628/ "));
        assertEquals("http://192.168.1.10:3628", ServerAddress.normalize("http://192.168.1.10:3628"));
        assertEquals("https://panel.example.com", ServerAddress.normalize("HTTPS://PANEL.EXAMPLE.COM:443///"));
        assertEquals("http://[::1]:3628", ServerAddress.normalize("http://[::1]:3628/"));
    }

    @Test public void rejectsCredentialsPathsAndNonWebSchemes() {
        for (String input : new String[] { "", "javascript:alert(1)", "file:///etc/passwd",
                "https://user:password@panel.test", "https://panel.test/dashboard", "https://panel.test/?token=x",
                "https://panel.test/#login", "https://panel.test:0", "https://panel.test:65536",
                "https://panel.test:", "https://panel.test\\@evil.test", "https://panel.test/%2f",
                "https://panel.test\n.evil.test", "intent://panel.test", "https://" }) {
            assertThrows(input, IllegalArgumentException.class, () -> ServerAddress.normalize(input));
        }
    }

    @Test public void aMachineOfTheHouseIsAskedAtThePanelsPort() {
        assertEquals("https://192.168.0.10:3628", ServerAddress.fromInput(" 192.168.0.10 "));
        assertEquals("https://nas:3628", ServerAddress.fromInput("NAS"));
        assertEquals("https://nas.local:3628", ServerAddress.fromInput("nas.local/"));
        // Said otherwise: a port, a scheme, or a name on the internet.
        assertEquals("https://192.168.0.10:8443", ServerAddress.fromInput("192.168.0.10:8443"));
        assertEquals("https://192.168.0.10", ServerAddress.fromInput("192.168.0.10:443"));
        assertEquals("http://192.168.0.10", ServerAddress.fromInput("http://192.168.0.10"));
        assertEquals("https://192.168.0.10", ServerAddress.fromInput("https://192.168.0.10"));
        assertEquals("https://panel.example.com", ServerAddress.fromInput("panel.example.com"));
        assertEquals("https://[fd00::1]", ServerAddress.fromInput("[fd00::1]"));
    }

    @Test public void anAddressCopiedFromABrowserLosesItsPage() {
        assertEquals("https://192.168.0.10:3628", ServerAddress.fromInput("https://192.168.0.10:3628/terminal?node=n1#x"));
        assertEquals("https://192.168.0.10:3628", ServerAddress.fromInput("192.168.0.10/home"));
        for (String input : new String[] { null, "", "https://", "/home", "https://user:password@panel.test/home", "javascript:alert(1)",
                "https://panel.test\\@evil.test/", "ftp://panel.test/", "192.168.0.10?x=1" }) {
            assertThrows(String.valueOf(input), IllegalArgumentException.class, () -> ServerAddress.fromInput(input));
        }
    }

    @Test public void navigationAndCredentialsAreBoundToExactOrigin() {
        String origin = "https://panel.test:3628";
        assertTrue(ServerAddress.sameOrigin(origin, "https://panel.test:3628/files?path=%2F"));
        assertFalse(ServerAddress.sameOrigin(origin, "http://panel.test:3628/files"));
        assertFalse(ServerAddress.sameOrigin(origin, "https://panel.test/files"));
        assertFalse(ServerAddress.sameOrigin(origin, "https://panel.test.evil.test:3628"));
        assertFalse(ServerAddress.sameOrigin(origin, "https://panel.test:3628@evil.test"));
        assertFalse(ServerAddress.sameOrigin(origin, "https://user@panel.test:3628"));
        assertFalse(ServerAddress.sameOrigin(origin, "blob:https://panel.test:3628/id"));
        assertFalse(ServerAddress.isWebLink("intent://host/#Intent;end"));
        assertFalse(ServerAddress.isWebLink("file:///sdcard/secrets"));
    }
}
