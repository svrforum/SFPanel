package com.sfpanel.android;

import org.junit.Test;
import static org.junit.Assert.*;

public class StartPageTest {
    @Test public void somebodyWhoNeverChoseOpensThePanelsOwnFirstPage() {
        assertEquals("/", StartPage.of(null));
    }

    @Test public void aChosenPageStays() {
        assertEquals("/terminal", StartPage.of("/terminal"));
        assertEquals("/dashboard", StartPage.of("/dashboard"));
        // Saved before the panel's coding page became its terminal.
        assertEquals("/terminal", StartPage.of("/ai"));
    }

    @Test public void aSignInEndsOnceAtTheFirstPageAfterIt() {
        StartPage.SignIn signIn = new StartPage.SignIn();
        assertFalse(signIn.ends("/login"));
        assertFalse(signIn.ends("/login"));
        // An older panel leads to its dashboard, this one to Home or back to where it was asked.
        assertTrue(signIn.ends("/dashboard"));
        // The page behind it in the same turn, and a dashboard opened an hour later, are no sign-in.
        assertFalse(signIn.ends("/home"));
        assertFalse(signIn.ends("/dashboard"));
        assertFalse(signIn.ends("/setup"));
        assertTrue(signIn.ends("/home"));
    }

    @Test public void withoutASignInNothingEnds() {
        StartPage.SignIn signIn = new StartPage.SignIn();
        assertFalse(signIn.ends("/dashboard"));
        assertFalse(signIn.ends(null));
    }

    @Test public void theStartPageOpensAfterASignInUnlessThePanelIsThere() {
        assertNull(StartPage.afterSignIn("/", "/home"));
        assertNull(StartPage.afterSignIn("/", "/dashboard"));
        assertNull(StartPage.afterSignIn("/terminal", "/terminal"));
        assertEquals("/terminal", StartPage.afterSignIn("/terminal", "/dashboard"));
        assertEquals("/dashboard", StartPage.afterSignIn("/dashboard", "/home"));
        assertEquals("/terminal", StartPage.afterSignIn("/terminal", null));
    }
}
