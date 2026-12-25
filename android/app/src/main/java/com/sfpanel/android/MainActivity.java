package com.sfpanel.android;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.net.Uri;
import android.net.http.SslError;
import android.os.Bundle;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.accessibility.AccessibilityManager;
import android.view.inputmethod.InputMethodManager;
import android.webkit.CookieManager;
import android.webkit.SslErrorHandler;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebStorage;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;
import org.json.JSONObject;
import org.json.JSONTokener;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Native connection/reading/composition UI around the server's same-origin SPA.
 * No JavascriptInterface is exposed to server content. */
public final class MainActivity extends Activity {
    // The panel's own palette (web/src/index.css): the app wraps that UI, so a
    // selected tile here and a selected row there are the same blue.
    private static final int BG      = 0xfff2f4f6;  // --background
    private static final int SURFACE = 0xffffffff;  // --card
    private static final int INK     = 0xff191f28;  // --foreground
    private static final int MUTED   = 0xff56606d;  // --muted-foreground
    private static final int ACCENT  = 0xff0a5dd6;  // --primary
    private static final int LINE    = 0xffe5e8eb;  // --border
    private static final int PICK_FILES = 10;
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private SharedPreferences prefs;
    private ServerStore store;
    private LinearLayout root;
    private WebView web;
    private TextView status;
    private ProgressBar progress;
    private EditText nameInput, addressInput;
    private Button connectButton;
    private Button retryButton;
    private ServerStore.Server current;
    private boolean connecting, pageFailed;
    private int generation;
    private String startPath = StartPage.HOME;
    private StartPage.SignIn signIn = new StartPage.SignIn();
    private ValueCallback<Uri[]> fileCallback;
    private PanelDownloads downloads;
    private SessionVault sessions;
    private PanelSession panelSession;
    private CertificateTrust certificates;
    private AppUpdates updates;
    CertificateTrust certificateTrust() { return certificates; }
    private LinearLayout terminalBar, keyDock, keyDockBody, panelChrome;
    // Two metric sets and the signals that pick one. windowFrame is scratch for
    // the pre-API-30 keyboard probe, which runs on every layout pass.
    private boolean compactBar, keyboardOpen;
    // The panel's terminal page has its own keys and composer (PanelVersion):
    // the app draws no key rows and leaves the page's in place.
    private boolean webInput;
    private final android.graphics.Rect windowFrame = new android.graphics.Rect();
    private android.view.ViewTreeObserver.OnGlobalLayoutListener layoutListener;
    // The bar's twelve keys, built once and only ever re-arranged.
    private LinearLayout keyRow, actionRow;
    private Button[] barKeys;
    private float[] barWeights;
    private int firstRowKeys;
    private Boolean wideBar;
    private static final String CAP = "cap", DOCK = "dock";
    private final Button[] dockTabs = new Button[3];
    private int dockGroup;
    private boolean shift, ctrl, alt;
    private Button shiftButton, ctrlButton, altButton, moreKeysButton;
    private TextView panelTitle;
    // What the page publishes on window.__sfpanel; null on a panel that
    // publishes nothing the app reads, which keeps the app's own list.
    // bridgeJson is the answer it was read from.
    private PanelNav panelNav;
    private String bridgeJson;
    // The page's path as the last address callback gave it: the title and the
    // terminal bar follow the same one.
    private String addressPath;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        prefs = getSharedPreferences("sfpanel", MODE_PRIVATE);
        store = new ServerStore(prefs);
        downloads = new PanelDownloads(this);
        certificates = new CertificateTrust(this);
        sessions = new SessionVault(this);
        updates = new AppUpdates(this, prefs);
        if (android.os.Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                    android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::goBack);
        }
        showHome();
        updates.check(false);
        if (state != null) {
            nameInput.setText(state.getString("draftName", ""));
            addressInput.setText(state.getString("draftAddress", ""));
        }
    }

    private int dp(float value) { return Math.round(value * getResources().getDisplayMetrics().density); }
    private float readingScale() { return prefs.getInt("readingSize", 100) / 100f; }
    // One table, two columns. compact is decided by available height, never by
    // a preference: the state that needs the room is the state that gets it.
    private int capHeight()  { return dp(compactBar ? 36 : 44); }
    private int capMargin()  { return dp(compactBar ? 1 : 2); }
    private int barPadding() { return dp(compactBar ? 3 : 6); }
    private int dockTab()    { return dp(compactBar ? 40 : 48); }
    private float capText()  { return (compactBar ? 12 : 13) * readingScale(); }
    private LinearLayout column() { LinearLayout v = new LinearLayout(this); v.setOrientation(LinearLayout.VERTICAL); return v; }
    private GradientDrawable surface(int color, int radius) {
        GradientDrawable d = new GradientDrawable(); d.setColor(color); d.setCornerRadius(dp(radius)); return d;
    }
    private TextView text(String value, int size, int color, boolean bold) {
        TextView v = new TextView(this); v.setText(value); v.setTextSize(size * readingScale()); v.setTextColor(color);
        v.setPadding(0, dp(5), 0, dp(5)); v.setLineSpacing(dp(3), 1);
        if (bold) v.setTypeface(null, Typeface.BOLD);
        return v;
    }
    private TextView heading(int resource, int size) {
        TextView v = text(getString(resource), size, INK, true);
        if (android.os.Build.VERSION.SDK_INT >= 28) v.setAccessibilityHeading(true);
        return v;
    }
    private Button button(String label, boolean primary, Runnable action) {
        Button b = new Button(this); b.setText(label); b.setAllCaps(false); b.setTextSize(16 * readingScale());
        b.setMinHeight(dp(52)); b.setMinimumHeight(dp(52)); b.setTextColor(primary ? Color.WHITE : INK);
        b.setPadding(dp(14), dp(8), dp(14), dp(8));
        b.setBackground(new android.graphics.drawable.RippleDrawable(
                android.content.res.ColorStateList.valueOf((ACCENT & 0x00ffffff) | 0x22000000), surface(primary ? ACCENT : 0xffdadee3, 14), null));
        b.setOnClickListener(v -> action.run());
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(-1, -2); p.topMargin = dp(10); b.setLayoutParams(p);
        return b;
    }
    private void setRoot() {
        // A ViewTreeObserver belongs to the window, not to the view it is asked
        // for: a listener registered here is merged into the window's observer
        // and is not dropped when this root is replaced. Unregister on the root
        // that is still attached, before it stops being the one that is.
        if (root != null && layoutListener != null) {
            android.view.ViewTreeObserver observer = root.getViewTreeObserver();
            if (observer.isAlive()) observer.removeOnGlobalLayoutListener(layoutListener);
        }
        root = column(); root.setBackgroundColor(BG); root.setFitsSystemWindows(false);
        root.setOnApplyWindowInsetsListener((v, insets) -> {
            if (android.os.Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                android.graphics.Insets ime = insets.getInsets(WindowInsets.Type.ime());
                v.setPadding(bars.left, bars.top, bars.right, Math.max(bars.bottom, ime.bottom));
            } else {
                v.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                        insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            }
            return android.os.Build.VERSION.SDK_INT >= 30 ? WindowInsets.CONSUMED : insets.consumeSystemWindowInsets();
        });
        terminalBar = null; keyDock = null; panelChrome = null; barKeys = null; wideBar = null;
        setContentView(root); root.requestApplyInsets();
        layoutListener = this::readWindow;
        root.getViewTreeObserver().addOnGlobalLayoutListener(layoutListener);
    }

    // Two signals, read on every layout pass and acted on only when one moved:
    // passes are frequent, and re-applying metrics inside each one would fight
    // the layout it runs in.
    private void readWindow() {
        if (root == null) return;
        boolean keyboard = keyboardVisible();
        boolean compact = keyboard || getResources().getConfiguration().screenHeightDp < 480;
        if (keyboard == keyboardOpen && compact == compactBar) return;
        keyboardOpen = keyboard; compactBar = compact;
        applyBarMetrics(); applyChrome();
    }
    // The toolbar carries navigation and the page menu, and neither is reachable
    // mid-typing; closing the keyboard brings them straight back. The keyboard
    // alone decides — a short window with no keyboard still needs its navigation
    // — and it is the wrapper that hides, so the progress bar inside keeps
    // whatever the page load last set on it.
    private void applyChrome() {
        if (panelChrome != null) panelChrome.setVisibility(keyboardOpen ? View.GONE : View.VISIBLE);
    }
    // All twelve on one line where there is width for them — the landscape
    // phone and the tablet, which is exactly where height is scarcest. The
    // buttons are detached and re-added, never rebuilt, so an armed modifier
    // and the fill that shows it survive the move. The second row goes away
    // rather than staying behind as an empty band.
    private void placeKeys() {
        boolean wide = getResources().getConfiguration().screenWidthDp >= 600;
        if (barKeys == null || (wideBar != null && wideBar == wide)) return;
        wideBar = wide;
        keyRow.removeAllViews(); actionRow.removeAllViews();
        for (int i = 0; i < barKeys.length; i++) {
            LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(0, -2, barWeights[i]);
            p.setMargins(capMargin(), capMargin(), capMargin(), capMargin());
            (wide || i < firstRowKeys ? keyRow : actionRow).addView(barKeys[i], p);
        }
        actionRow.setVisibility(wide ? View.GONE : View.VISIBLE);
    }
    // API 30 and up asks the window. Below it the window is adjustResize, so
    // the keyboard is measured as the part of the display the window no longer
    // reaches: the visible display frame against the display's own height, both
    // read fresh. The status bar is inside that difference too, which is why the
    // threshold is a keyboard's worth of pixels and not any shortfall at all.
    // Nothing is remembered between calls, so a rotation — or a font-scale or
    // uiMode change — with the keyboard still up cannot seed a wrong answer.
    private boolean keyboardVisible() {
        if (android.os.Build.VERSION.SDK_INT >= 30) {
            WindowInsets insets = root.getRootWindowInsets();
            return insets != null && insets.isVisible(WindowInsets.Type.ime());
        }
        root.getWindowVisibleDisplayFrame(windowFrame);
        return getResources().getDisplayMetrics().heightPixels - windowFrame.height() > dp(180);
    }
    // Every cap that already exists follows the metrics, not just the ones
    // built after the switch: both bar rows, the dock's tabs, and whatever
    // renderKeyDock last put in the body.
    private void applyBarMetrics() {
        if (terminalBar == null) return;
        terminalBar.setPadding(barPadding(), barPadding(), barPadding(), barPadding());
        resize(terminalBar);
    }
    private void resize(ViewGroup group) {
        for (int i = 0; i < group.getChildCount(); i++) {
            View child = group.getChildAt(i);
            if (CAP.equals(child.getTag())) sizeCap((Button) child);
            else if (DOCK.equals(child.getTag())) { child.getLayoutParams().height = dockTab(); child.requestLayout(); }
            else if (child instanceof ViewGroup) resize((ViewGroup) child);
        }
    }

    private void showHome() {
        generation++; connecting = false; current = null; closeWeb(); setRoot();
        ScrollView scroll = new ScrollView(this); scroll.setFillViewport(true);
        LinearLayout body = column(); body.setPadding(dp(24), dp(20), dp(24), dp(32));
        scroll.addView(body); root.addView(scroll, new LinearLayout.LayoutParams(-1, -1));
        LinearLayout homeHeader = new LinearLayout(this); homeHeader.setGravity(Gravity.CENTER_VERTICAL); body.addView(homeHeader);
        homeHeader.addView(text("SFPanel", 24, INK, true), new LinearLayout.LayoutParams(0, -2, 1));
        // A title and one control, not two labels competing: the gear carries
        // its own label as the description a screen reader announces.
        Button options = compactButton("⚙", this::showOptions);
        options.setTextSize(20 * readingScale()); options.setContentDescription(getString(R.string.options));
        homeHeader.addView(options, new LinearLayout.LayoutParams(-2, -2));
        // With no server saved the form is the screen: there is one thing to do.
        java.util.List<ServerStore.Server> servers = store.list();
        body.addView(heading(servers.isEmpty() ? R.string.connect_title : R.string.saved_servers, 18));

        // The servers lead: one card, a row each, hairlines between them.
        LinearLayout.LayoutParams listParams = new LinearLayout.LayoutParams(-1, -2); listParams.topMargin = dp(8);
        if (!servers.isEmpty()) {
            LinearLayout list = column(); list.setBackground(surface(SURFACE, 16)); body.addView(list, listParams);
            for (ServerStore.Server server : servers) {
                if (list.getChildCount() > 0) {
                    View line = new View(this); line.setBackgroundColor(LINE);
                    list.addView(line, new LinearLayout.LayoutParams(-1, dp(1)));
                }
                list.addView(serverRow(server));
            }
        }

        LinearLayout card = column(); card.setPadding(dp(20), dp(16), dp(20), dp(20)); card.setBackground(surface(SURFACE, 16));
        addressInput = field(card, R.string.server_address, R.string.server_address_hint, true);
        card.addView(text(getString(R.string.address_help), 14, MUTED, false));
        nameInput = field(card, R.string.server_name, R.string.server_name_hint, false);
        connectButton = button(getString(R.string.connect), true, () -> {
            try {
                String address = ServerAddress.fromInput(addressInput.getText().toString());
                String name = nameInput.getText().toString().trim();
                requestConnect(new ServerStore.Server(name.isEmpty() ? Uri.parse(address).getHost() : name, address));
            } catch (IllegalArgumentException e) { addressInput.setError(getString(R.string.invalid_address)); addressInput.requestFocus(); }
        });
        card.addView(connectButton);
        if (!servers.isEmpty()) {
            // The one thing to do on this screen, shaped like it.
            Button addServer = button(getString(R.string.add_server), true,
                    () -> card.setVisibility(card.getVisibility() == View.VISIBLE ? View.GONE : View.VISIBLE));
            addServer.setMinHeight(dp(48)); addServer.setMinimumHeight(dp(48));
            addServer.setBackground(new android.graphics.drawable.RippleDrawable(
                    android.content.res.ColorStateList.valueOf((ACCENT & 0x00ffffff) | 0x22000000), surface(ACCENT, 12), null));
            LinearLayout.LayoutParams addParams = new LinearLayout.LayoutParams(-1, -2); addParams.topMargin = dp(16);
            body.addView(addServer, addParams);
            // One primary on the screen at a time: the form is what the button opens.
            card.setVisibility(View.GONE);
        }
        LinearLayout.LayoutParams cardParams = new LinearLayout.LayoutParams(-1, -2); cardParams.topMargin = dp(12);
        body.addView(card, cardParams);

        status = text("", 15, MUTED, false); status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE); body.addView(status);
        TextView homeStatus = status; homeStatus.setVisibility(View.GONE);
        homeStatus.addTextChangedListener(new android.text.TextWatcher() {
            public void beforeTextChanged(CharSequence s, int start, int count, int after) { }
            public void onTextChanged(CharSequence s, int start, int before, int count) { homeStatus.setVisibility(s.length() == 0 ? View.GONE : View.VISIBLE); }
            public void afterTextChanged(android.text.Editable s) { }
        });
        // The privacy note is a footnote, not the loudest copy on the screen.
        body.addView(text(getString(R.string.privacy_help), 12, MUTED, false));
    }

    /** One saved server: a status dot, the name over the address, and a menu of
     * its own. The row opens the server; only the ⋯ opens the menu.
     * The dot stays MUTED because nothing keeps the health check's answer —
     * HealthCheck.check runs once per connect and its result is read and
     * dropped, so a green dot here would be a guess, not a status. */
    private LinearLayout serverRow(ServerStore.Server server) {
        LinearLayout row = new LinearLayout(this); row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(dp(16), dp(8), dp(16), dp(8)); row.setMinimumHeight(dp(64));
        row.setLayoutParams(new LinearLayout.LayoutParams(-1, -2));
        // The mask bounds the ripple: without one it spreads past the row and
        // over the card's rounded corners.
        row.setBackground(new android.graphics.drawable.RippleDrawable(
                android.content.res.ColorStateList.valueOf((ACCENT & 0x00ffffff) | 0x22000000), null, surface(Color.WHITE, 16)));
        row.setContentDescription(getString(R.string.open_server, server.name()) + ", " + server.address());
        row.setOnClickListener(v -> requestConnect(server));
        View dot = new View(this); dot.setBackground(surface(MUTED, 4));
        LinearLayout.LayoutParams dotParams = new LinearLayout.LayoutParams(dp(8), dp(8)); dotParams.rightMargin = dp(12);
        row.addView(dot, dotParams);
        LinearLayout labels = column(); row.addView(labels, new LinearLayout.LayoutParams(0, -2, 1));
        TextView name = text(server.name(), 16, INK, false); name.setPadding(0, 0, 0, 0);
        name.setSingleLine(true); name.setEllipsize(android.text.TextUtils.TruncateAt.END);
        TextView address = text(server.address(), 13, MUTED, false); address.setPadding(0, 0, 0, 0);
        address.setSingleLine(true); address.setEllipsize(android.text.TextUtils.TruncateAt.END);
        labels.addView(name); labels.addView(address);
        Button menu = compactButton("⋯", () -> { });
        menu.setContentDescription(getString(R.string.server_actions, server.name()));
        menu.setOnClickListener(v -> showServerMenu(menu, server));
        row.addView(menu, new LinearLayout.LayoutParams(dp(44), dp(44)));
        return row;
    }

    private void showServerMenu(View anchor, ServerStore.Server server) {
        android.widget.PopupMenu popup = new android.widget.PopupMenu(this, anchor);
        popup.getMenu().add(0, 1, 0, R.string.remove);
        if (certificates.pin(server.address()) != null) popup.getMenu().add(0, 2, 1, R.string.forget_certificate);
        popup.setOnMenuItemClickListener(item -> {
            if (item.getItemId() == 1) new AlertDialog.Builder(this)
                    .setTitle(getString(R.string.remove_server, server.name())).setMessage(R.string.remove_message)
                    .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.remove, (d, w) -> { store.remove(server); sessions.remove(server.address()); certificates.remove(server.address()); showHome(); }).show();
            else new AlertDialog.Builder(this).setTitle(R.string.forget_certificate).setMessage(server.address())
                    .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.remove, (d, w) -> { certificates.remove(server.address()); showHome(); }).show();
            return true;
        });
        popup.show();
    }

    private EditText field(LinearLayout parent, int label, int hint, boolean address) {
        EditText input = new EditText(this); input.setId(View.generateViewId()); input.setSingleLine(true);
        input.setTextSize(16 * readingScale()); input.setTextColor(INK); input.setHintTextColor(MUTED);
        input.setMinHeight(dp(56)); input.setPadding(dp(10), dp(8), dp(10), dp(8)); input.setHint(hint);
        input.setInputType(address ? InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI : InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_WORDS);
        TextView title = text(getString(label), 14, INK, true); title.setLabelFor(input.getId()); parent.addView(title); parent.addView(input);
        return input;
    }

    private void requestConnect(ServerStore.Server server) {
        if (connecting) return;
        if (server.address().startsWith("http://")) {
            new AlertDialog.Builder(this).setTitle(R.string.http_title).setMessage(getString(R.string.http_message, server.address()))
                    .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.continue_action, (d, w) -> connect(server, null)).show();
        } else connect(server, null);
    }

    /** was: the server's entry under its old address, which goes once the new one is reached; null for none. */
    private void connect(ServerStore.Server server, ServerStore.Server was) {
        if (connecting) return;
        connecting = true; connectButton.setEnabled(false); status.setText(R.string.connecting);
        ((InputMethodManager) getSystemService(INPUT_METHOD_SERVICE)).hideSoftInputFromWindow(addressInput.getWindowToken(), 0);
        int request = ++generation;
        worker.execute(() -> {
            HealthCheck.Answer answer = HealthCheck.ask(server.address(), certificates.pin(server.address()));
            int reason = answer.error;
            java.security.cert.X509Certificate inspected = null;
            if (reason == R.string.certificate_failed) {
                try { inspected = PrivateTls.inspect(server.address()); }
                // No certificate came at all: what listens there does not speak TLS.
                catch (javax.net.ssl.SSLException | java.io.EOFException e) { reason = R.string.no_tls; }
                catch (java.io.IOException e) { reason = R.string.connection_failed; }
                catch (Exception ignored) { }
            }
            int error = reason;
            java.security.cert.X509Certificate candidate = inspected;
            runOnUiThread(() -> {
                if (isDestroyed() || request != generation) return;
                connecting = false; connectButton.setEnabled(true);
                if (error == R.string.certificate_failed && candidate != null) { confirmCertificate(server, was, candidate, request); return; }
                if (error == R.string.panel_is_https) { offerHttps(server); return; }
                if (error != 0) { status.setText(error); status.setTextColor(0xffc20d1c); return; }
                webInput = PanelVersion.webInput(answer.version);
                if (was != null) { store.remove(was); sessions.remove(was.address()); }
                store.save(server); openPanel(server);
            });
        });
    }

    private void offerHttps(ServerStore.Server server) {
        status.setText("");
        ServerStore.Server secure = new ServerStore.Server(server.name(), "https" + server.address().substring("http".length()));
        new AlertDialog.Builder(this).setTitle(R.string.panel_is_https).setMessage(secure.address())
                .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.connect_https, (d, w) -> connect(secure, server)).show();
    }

    private void confirmCertificate(ServerStore.Server server, ServerStore.Server was, java.security.cert.X509Certificate cert, int request) {
        try {
            String pin = PrivateTls.fingerprint(cert);
            boolean changed = certificates.pin(server.address()) != null;
            String details = getString(R.string.certificate_prompt, changed ? getString(R.string.certificate_renewed) + "\n\n" : "",
                    pin.replaceAll("(..)(?!$)", "$1:"), server.address(), cert.getSubjectX500Principal().getName(),
                    cert.getIssuerX500Principal().getName(), cert.getNotAfter().toString());
            TextView content = text(details, 15, INK, false); content.setTextIsSelectable(true); content.setPadding(dp(20), dp(12), dp(20), dp(12));
            ScrollView scroll = new ScrollView(this); scroll.addView(content);
            new AlertDialog.Builder(this).setTitle(changed ? R.string.certificate_changed : R.string.first_connection)
                    .setView(scroll).setNegativeButton(R.string.cancel, (d, w) -> status.setText(R.string.certificate_failed))
                    .setPositiveButton(R.string.trust_certificate, (d, w) -> {
                        if (request != generation || isDestroyed()) return;
                        certificates.save(server.address(), pin); connect(server, was);
                    }).show();
        } catch (Exception e) { status.setText(R.string.certificate_failed); }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private void openPanel(ServerStore.Server server) {
        closeWeb(); current = server; panelNav = null; bridgeJson = null; addressPath = null; signIn = new StartPage.SignIn(); setRoot();
        // The toolbar and its progress strip travel together: one wrapper is one
        // thing for the keyboard to push off the screen.
        panelChrome = column(); root.addView(panelChrome); applyChrome();
        LinearLayout toolbar = new LinearLayout(this); toolbar.setGravity(Gravity.CENTER_VERTICAL); toolbar.setBackgroundColor(SURFACE);
        toolbar.addView(compactButton(getString(R.string.all_features), this::showNavigation), new LinearLayout.LayoutParams(-2, dp(48)));
        panelTitle = text(server.name(), 14, INK, true); panelTitle.setMaxLines(1); panelTitle.setEllipsize(android.text.TextUtils.TruncateAt.END);
        panelTitle.setPadding(dp(8), 0, dp(8), 0); toolbar.addView(panelTitle, new LinearLayout.LayoutParams(0, dp(48), 1)); panelTitle.setGravity(Gravity.CENTER_VERTICAL);
        Button tools = compactButton("⋯", this::showTools); tools.setContentDescription(getString(R.string.page_tools));
        toolbar.addView(tools, new LinearLayout.LayoutParams(dp(48), dp(48))); panelChrome.addView(toolbar);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal); progress.setMax(100); panelChrome.addView(progress, new LinearLayout.LayoutParams(-1, dp(3)));
        status = text(getString(R.string.page_loading), 14, MUTED, false); status.setPadding(dp(16), dp(4), dp(16), dp(4));
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE); root.addView(status);
        retryButton = button(getString(R.string.retry), true, () -> { if (web != null) web.loadUrl(server.address() + startPath); });
        retryButton.setVisibility(View.GONE); root.addView(retryButton);
        web = new WebView(this); web.setContentDescription(getString(R.string.panel_label));
        WebSettings settings = web.getSettings(); settings.setJavaScriptEnabled(true); settings.setDomStorageEnabled(true);
        settings.setAllowFileAccess(false); settings.setAllowContentAccess(false); settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setSupportZoom(true); settings.setBuiltInZoomControls(true); settings.setDisplayZoomControls(false);
        settings.setTextZoom(Math.round(100 * getResources().getConfiguration().fontScale * readingScale()));
        settings.setUserAgentString(settings.getUserAgentString() + " SFPanelAndroid/0.1");
        settings.setMediaPlaybackRequiresUserGesture(true); settings.setSafeBrowsingEnabled(true);
        CookieManager.getInstance().setAcceptThirdPartyCookies(web, false);
        web.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                String target = request.getUrl().toString();
                if (ServerAddress.sameOrigin(server.address(), target)) return false;
                if (request.isForMainFrame() && request.hasGesture()) externalLink(target);
                return true;
            }
            @Override public void onPageStarted(WebView view, String url, android.graphics.Bitmap icon) {
                pageFailed = false; retryButton.setVisibility(View.GONE); progress.setVisibility(View.VISIBLE); status.setVisibility(View.VISIBLE); status.setText(R.string.page_loading);
                status.setTextColor(MUTED);
            }
            @Override public void onPageFinished(WebView view, String url) {
                if (web != view) return;
                progress.setVisibility(View.GONE);
                if (!pageFailed) status.setVisibility(View.GONE);
                installEnhancements();
                updateTerminalBar(url);
                readBridge();
            }
            @Override public void doUpdateVisitedHistory(WebView view, String url, boolean reload) {
                updateTerminalBar(url);
                readBridge();
                // The panel goes on from here by itself in the same turn, and each
                // of its moves is told: where it stands is known a moment later.
                if (signIn.ends(Uri.parse(url).getPath())) view.postDelayed(() -> {
                    String next = web == view ? StartPage.afterSignIn(startPath, addressPath) : null;
                    if (next != null) navigate(next);
                }, 100);
            }
            @Override public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request.isForMainFrame()) showPageError(R.string.connection_failed);
            }
            @Override public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse response) {
                if (request.isForMainFrame() && response.getStatusCode() >= 400) showPageError(R.string.page_failed);
            }
            // Only an explicitly approved, unexpired leaf certificate for this
            // exact origin may proceed. All other TLS failures are cancelled.
            @SuppressLint("WebViewClientOnReceivedSslError")
            @Override public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
                if (certificates.accepts(server.address(), error)) handler.proceed();
                else { handler.cancel(); showPageError(R.string.certificate_failed); }
            }
            @Override public boolean onRenderProcessGone(WebView view, android.webkit.RenderProcessGoneDetail detail) {
                showHome(); status.setText(R.string.page_failed); return true;
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override public void onProgressChanged(WebView view, int value) { if (web == view) progress.setProgress(value); }
            // The page renames its tab when the server it shows changes.
            @Override public void onReceivedTitle(WebView view, String title) { if (web == view) readBridge(); }
            @Override public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> callback, FileChooserParams params) {
                if (fileCallback != null) fileCallback.onReceiveValue(null);
                fileCallback = callback;
                Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
                intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, params.getMode() == FileChooserParams.MODE_OPEN_MULTIPLE);
                String[] types = java.util.Arrays.stream(params.getAcceptTypes()).filter(s -> s.contains("/")).toArray(String[]::new);
                if (types.length > 0) intent.putExtra(Intent.EXTRA_MIME_TYPES, types);
                try { startActivityForResult(Intent.createChooser(intent, getString(R.string.file_picker)), PICK_FILES); }
                catch (ActivityNotFoundException e) { callback.onReceiveValue(null); fileCallback = null; toast(R.string.no_browser); }
                return true;
            }
        });
        web.setDownloadListener((url, ua, disposition, mime, length) -> downloads.request(web, server.address(), url, disposition, mime));
        root.addView(web, new LinearLayout.LayoutParams(-1, 0, 1));
        if (!webInput) addTerminalBar();
        panelSession = PanelSession.attach(this, web, sessions, server.address());
        web.loadUrl(server.address() + startPath);
    }

    private Button compactButton(String label, Runnable action) {
        Button b = button(label, false, action); b.setTextSize(13 * readingScale());
        b.setPadding(dp(8), 0, dp(8), 0); b.setMinHeight(dp(48)); b.setMinimumHeight(dp(48));
        b.setMinWidth(dp(48)); b.setMinimumWidth(dp(48)); b.setBackgroundColor(Color.TRANSPARENT); b.setStateListAnimator(null); b.setElevation(0);
        b.setLayoutParams(new LinearLayout.LayoutParams(-2, dp(48))); return b;
    }
    // A key looks like a key: a rounded cap on the bar, and a pressed fill so
    // a thumb sees the hit even when the key sends something invisible.
    private StateListDrawable keyCap() {
        StateListDrawable cap = new StateListDrawable();
        GradientDrawable pressed = surface(0xffe7effb, 10);
        GradientDrawable rest = surface(SURFACE, 10);
        rest.setStroke(dp(1), LINE);
        cap.addState(new int[]{android.R.attr.state_pressed}, pressed);
        cap.addState(new int[0], rest);
        return cap;
    }
    private void addBarKey(LinearLayout row, String label, String code, int description) {
        Button key = barButton(row, label, 1f, () -> sendKey(code));
        if (description != 0) key.setContentDescription(getString(description));
    }
    private Button barButton(LinearLayout row, String label, float weight, Runnable action) {
        Button b = compactButton(label, action); b.setTag(CAP); b.setBackground(keyCap());
        // The label keeps its one line, the cap grows around it, and the label
        // sizes itself down to whatever the cap can hold. At the system's
        // largest font scale a fixed dp(44) box wrapped "Enter" into a second
        // line it had no room for: the cap read "Ent" and the row stepped down
        // to align baselines with its neighbours. setMaxLines, not
        // setSingleLine — single-line mode scrolls horizontally, so a label
        // never wraps, always "fits", and the auto-sizing in sizeCap never fires.
        b.setMaxLines(1); b.setEllipsize(android.text.TextUtils.TruncateAt.END);
        b.setPadding(dp(6), 0, dp(6), 0);
        row.addView(b, new LinearLayout.LayoutParams(0, -2, weight)); sizeCap(b);
        return b;
    }
    private void sizeCap(Button cap) {
        cap.setMinHeight(capHeight()); cap.setMinimumHeight(capHeight());
        // The floor stays where it was; only the ceiling moves with the metrics,
        // so a large font scale shrinks the label instead of clipping it at
        // either size of cap.
        cap.setAutoSizeTextTypeUniformWithConfiguration(Math.round(7 * readingScale()),
                Math.round(capText()), 1, android.util.TypedValue.COMPLEX_UNIT_SP);
        ViewGroup.LayoutParams p = cap.getLayoutParams();
        if (p instanceof LinearLayout.LayoutParams) ((LinearLayout.LayoutParams) p).setMargins(capMargin(), capMargin(), capMargin(), capMargin());
        cap.requestLayout();
    }
    // The dock's tabs and its output actions are not caps — they are rows of
    // plain labels, and they follow dockTab() rather than capHeight().
    private Button dockButton(LinearLayout row, String label, Runnable action) {
        Button b = compactButton(label, action); b.setTag(DOCK);
        row.addView(b, new LinearLayout.LayoutParams(0, dockTab(), 1));
        return b;
    }
    private void addTerminalBar() {
        terminalBar = column(); terminalBar.setBackgroundColor(BG); terminalBar.setPadding(barPadding(), barPadding(), barPadding(), barPadding());
        terminalBar.setVisibility(View.GONE); root.addView(terminalBar);
        // Row one is the keys a CLI hint names — the arrows above all. They
        // used to live inside the Tools dock, so a prompt that said
        // "shift + ←" pointed at a key that was one tap out of sight.
        keyRow = new LinearLayout(this); keyRow.setBaselineAligned(false); terminalBar.addView(keyRow);
        addBarKey(keyRow, "←", "\u001b[D", R.string.key_left);
        addBarKey(keyRow, "↑", "\u001b[A", R.string.key_up);
        addBarKey(keyRow, "↓", "\u001b[B", R.string.key_down);
        addBarKey(keyRow, "→", "\u001b[C", R.string.key_right);
        addBarKey(keyRow, "Esc", "\u001b", 0);
        addBarKey(keyRow, "Tab", "\t", 0);
        addBarKey(keyRow, "Enter", "\r", 0);

        actionRow = new LinearLayout(this); actionRow.setBaselineAligned(false); terminalBar.addView(actionRow);
        shiftButton = barButton(actionRow, "Shift", 1f, () -> { shift = !shift; updateModifiers(); });
        ctrlButton  = barButton(actionRow, "Ctrl",  1f, () -> { ctrl  = !ctrl;  updateModifiers(); });
        altButton   = barButton(actionRow, "Alt",   1f, () -> { alt   = !alt;   updateModifiers(); });
        Button write = barButton(actionRow, getString(R.string.input_short), 1.4f, () -> compose(""));
        write.setContentDescription(getString(R.string.write_prompt));
        moreKeysButton = barButton(actionRow, getString(R.string.keys_short), 1.4f, this::showKeypad);
        moreKeysButton.setContentDescription(getString(R.string.keys_more));
        // The rows as built are the narrow shape, and the seam between them is
        // where placeKeys cuts the line when it puts the keys back.
        firstRowKeys = keyRow.getChildCount();
        barKeys = new Button[firstRowKeys + actionRow.getChildCount()];
        barWeights = new float[barKeys.length];
        for (int i = 0; i < barKeys.length; i++) {
            barKeys[i] = (Button) (i < firstRowKeys ? keyRow.getChildAt(i) : actionRow.getChildAt(i - firstRowKeys));
            barWeights[i] = ((LinearLayout.LayoutParams) barKeys[i].getLayoutParams()).weight;
        }
        placeKeys();
        // The dock is a surface of its own: its keys carry no cap of their own,
        // so on the bar's grey they read as text floating over the bar.
        keyDock = column(); keyDock.setBackgroundColor(BG); keyDock.setVisibility(View.GONE); terminalBar.addView(keyDock);
        View dockEdge = new View(this); dockEdge.setBackgroundColor(LINE);
        keyDock.addView(dockEdge, new LinearLayout.LayoutParams(-1, dp(1)));
        LinearLayout tabs = new LinearLayout(this); keyDock.addView(tabs);
        int[] groups = {R.string.dock_move, R.string.dock_shortcuts, R.string.dock_output};
        for (int i = 0; i < groups.length; i++) {
            final int group = i;
            dockTabs[i] = dockButton(tabs, getString(groups[i]), () -> { dockGroup = group; renderKeyDock(); });
        }
        keyDockBody = column(); keyDock.addView(keyDockBody);
        renderKeyDock();
    }
    private void showKeypad() {
        if (keyDock == null) return;
        setKeyDockOpen(keyDock.getVisibility() != View.VISIBLE);
    }
    private void setKeyDockOpen(boolean open) {
        if (keyDock == null) return;
        keyDock.setVisibility(open ? View.VISIBLE : View.GONE);
        moreKeysButton.setText(getString(open ? R.string.collapse_tools : R.string.keys_short));
        moreKeysButton.setContentDescription(getString(open ? R.string.collapse_tools : R.string.keys_more));
        moreKeysButton.setSelected(open);
        if (android.os.Build.VERSION.SDK_INT >= 30) moreKeysButton.setStateDescription(getString(open ? R.string.expanded : R.string.collapsed));
    }
    private void renderKeyDock() {
        keyDockBody.removeAllViews();
        for (int i = 0; i < dockTabs.length; i++) {
            dockTabs[i].setSelected(i == dockGroup);
            dockTabs[i].setTextColor(i == dockGroup ? Color.WHITE : INK);
            dockTabs[i].setBackground(surface(i == dockGroup ? ACCENT : BG, 8));
        }
        if (dockGroup == 0) {
            addDockKeys(new String[]{"Home", "End", "PgUp", "PgDn"}, new String[]{"\u001b[H", "\u001b[F", "\u001b[5~", "\u001b[6~"});
        } else if (dockGroup == 1) {
            // Shift+Enter sends a newline, not the CSI-u form for it: tmux
            // collapses \u001b[13;2u to a plain carriage return before the pane
            // ever sees it, so the key used to submit the message it was meant
            // to break. Codex lists ctrl-j first among its newline keys, and a
            // newline byte reaches the pane through tmux untouched.
            addDockKeys(new String[]{"Shift+Tab", "Shift+Enter"}, new String[]{"\u001b[Z", "\n"});
            // The four keys Codex binds to its queued-message actions, which a
            // prompt names out loud ("shift + ← to answer"). Pre-composed, like
            // Shift+Tab above: the label clears the armed modifiers before
            // sendKey, so TerminalKeys passes the sequence through as written.
            addDockKeys(new String[]{"Shift+←", "Shift+→", "Alt+↑", "Alt+↓"},
                    new String[]{"\u001b[1;2D", "\u001b[1;2C", "\u001b[1;3A", "\u001b[1;3B"},
                    new String[]{"Shift + " + getString(R.string.key_left), "Shift + " + getString(R.string.key_right),
                            "Alt + " + getString(R.string.key_up), "Alt + " + getString(R.string.key_down)});
            addDockKeys(new String[]{"Ctrl+C", "Ctrl+D", "Ctrl+Z"}, new String[]{"\u0003", "\u0004", "\u001a"});
        } else {
            LinearLayout history = new LinearLayout(this); keyDockBody.addView(history);
            dockButton(history, getString(R.string.scroll_up), () -> scroll(-1));
            dockButton(history, getString(R.string.scroll_down), () -> scroll(1));
            dockButton(history, getString(R.string.scroll_bottom), () -> scroll(0));
            LinearLayout actions = new LinearLayout(this); keyDockBody.addView(actions);
            dockButton(actions, getString(R.string.read_output), () -> { setKeyDockOpen(false); readOutput(); });
            dockButton(actions, getString(R.string.search_output), () -> { setKeyDockOpen(false); searchOutput(); });
        }
        updateModifiers();
    }
    // The dock's keys are the bar's keys that did not fit on it, so they wear
    // the same cap. Before this they were bare labels a few pixels under a row
    // of capped ones — the same action in two visual languages, which read as
    // unfinished next to the bar it hangs from.
    private void addDockKeys(String[] labels, String[] codes) { addDockKeys(labels, codes, null); }
    private void addDockKeys(String[] labels, String[] codes, String[] descriptions) {
        LinearLayout row = new LinearLayout(this); row.setBaselineAligned(false); keyDockBody.addView(row);
        for (int i = 0; i < labels.length; i++) {
            String label = labels[i], code = codes[i];
            Button key = barButton(row, label, 1f, () -> {
                // A plus anywhere but the front means the label spells out the
                // modifiers it wants, and those are the only ones that may reach
                // the pane: an armed Shift must not ride along on Alt+↑. Every
                // combination in this dock is written "<modifier>+<key>", and its
                // plain keys — Home, End, PgUp, PgDn — carry no plus at all.
                if (label.indexOf('+') > 0) { shift = false; ctrl = false; alt = false; }
                sendKey(code);
            });
            // A glyph is not a label a screen reader can read out: the arrows in
            // the dock borrow the descriptions the bar's own arrows carry.
            if (descriptions != null) key.setContentDescription(descriptions[i]);
        }
    }
    private void showNavigation() {
        // Positional with R.array.feature_names in both locales, and with the
        // group boundaries below. Server v0.76.0 merged /ai into /terminal, so
        // the sheet lists the page once.
        String[] paths = {"/dashboard", "/terminal", "/files", "/docker", "/appstore", "/services", "/processes", "/cron", "/logs", "/network", "/firewall", "/disk", "/packages", "/cluster", "/settings"};
        String[] names = getResources().getStringArray(R.array.feature_names);
        LinearLayout body = column(); body.setPadding(dp(16), dp(8), dp(16), dp(16));
        TextView server = text(current.name() + " · " + current.address(), 13, MUTED, false); body.addView(server);
        EditText search = new EditText(this); search.setSingleLine(true); search.setHint(R.string.find_feature); search.setContentDescription(getString(R.string.find_feature)); search.setMinHeight(dp(48)); body.addView(search);
        ScrollView scroll = new ScrollView(this); LinearLayout entries = column(); scroll.addView(entries); body.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle(R.string.all_features).setView(body).setNegativeButton(R.string.close, null).create();
        // The panel's own menu when it publishes one; the paths above on a panel
        // that publishes none. drawn is the bridge answer the sheet shows.
        String[] drawn = {null};
        Runnable render = () -> {
            PanelNav nav = panelNav;
            drawn[0] = bridgeJson;
            entries.removeAllViews();
            String query = search.getText().toString().trim().toLowerCase(java.util.Locale.ROOT);
            String pagePath = web == null || web.getUrl() == null ? null : Uri.parse(web.getUrl()).getPath();
            int matches = 0;
            if (nav != null) {
                java.util.List<java.util.List<PanelNav.Hit>> found = nav.search(query);
                for (int group = 0; group < found.size(); group++) {
                    java.util.List<PanelNav.Hit> hits = found.get(group);
                    if (hits.isEmpty()) continue;
                    String title = nav.groups.get(group).title;
                    if (!title.isEmpty()) entries.addView(featureHeading(title));
                    else if (entries.getChildCount() > 0) entries.addView(new View(this), new LinearLayout.LayoutParams(-1, dp(12)));
                    LinearLayout row = null;
                    for (int i = 0; i < hits.size(); i++) {
                        PanelNav.Hit hit = hits.get(i);
                        if (i % 2 == 0) { row = new LinearLayout(this); entries.addView(row); }
                        boolean selected = hit.tab ? PanelNav.selected(hit.path, pagePath) : nav.itemSelected(hit.item, pagePath);
                        row.addView(featureButton(hit.label, hit.description, hit.path, selected, dialog), featureCell()); matches++;
                    }
                    if (hits.size() % 2 == 1) row.addView(new View(this), featureCell());
                }
            } else {
                int[] headings = {R.string.nav_work, R.string.nav_services, R.string.nav_system};
                int[] starts = {0, 3, 9, paths.length};
                for (int group = 0; group < headings.length; group++) {
                    LinearLayout row = null;
                    int count = 0;
                    for (int i = starts[group]; i < starts[group + 1]; i++) {
                        if (!(names[i] + " " + paths[i]).toLowerCase(java.util.Locale.ROOT).contains(query)) continue;
                        if (count == 0) entries.addView(featureHeading(getString(headings[group])));
                        if (count % 2 == 0) { row = new LinearLayout(this); entries.addView(row); }
                        String path = paths[i];
                        row.addView(featureButton(names[i], null, path, PanelNav.selected(path, pagePath), dialog), featureCell()); count++; matches++;
                    }
                    if (count % 2 == 1) row.addView(new View(this), featureCell());
                }
            }
            if (matches == 0) entries.addView(text(getString(R.string.no_features), 15, MUTED, false));
        };
        search.addTextChangedListener(new android.text.TextWatcher() {
            public void beforeTextChanged(CharSequence s, int start, int count, int after) { }
            public void onTextChanged(CharSequence s, int start, int before, int count) { render.run(); }
            public void afterTextChanged(android.text.Editable s) { }
        });
        render.run();
        LinearLayout footer = new LinearLayout(this); body.addView(footer);
        footer.addView(compactButton(getString(R.string.servers), () -> { dialog.dismiss(); confirmHome(); }), new LinearLayout.LayoutParams(0, dp(48), 1));
        footer.addView(compactButton(getString(R.string.options), () -> { dialog.dismiss(); showOptions(); }), new LinearLayout.LayoutParams(0, dp(48), 1));
        if (web != null) ((InputMethodManager) getSystemService(INPUT_METHOD_SERVICE)).hideSoftInputFromWindow(web.getWindowToken(), 0);
        dialog.setOnShowListener(d -> {
            dialog.getWindow().setGravity(Gravity.BOTTOM);
            dialog.getWindow().setLayout(-1, (int) (getResources().getDisplayMetrics().heightPixels * .85));
            dialog.getWindow().setSoftInputMode(android.view.WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN | android.view.WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        });
        dialog.show();
        // A server picked where neither the address nor the title changes (the
        // settings) is only in the bridge: read it now, and redraw if it moved.
        readBridge(() -> { if (dialog.isShowing() && !java.util.Objects.equals(drawn[0], bridgeJson)) render.run(); });
    }
    private TextView featureHeading(String title) {
        TextView heading = text(title, 13, MUTED, true);
        heading.setPadding(dp(4), dp(16), dp(4), dp(6));
        if (android.os.Build.VERSION.SDK_INT >= 28) heading.setAccessibilityHeading(true);
        return heading;
    }
    private Button featureButton(String label, String description, String path, boolean selected, AlertDialog dialog) {
        Button item = compactButton(label, () -> { dialog.dismiss(); navigate(path); });
        if (description != null) item.setContentDescription(description);
        item.setGravity(Gravity.START | Gravity.CENTER_VERTICAL); item.setMaxLines(2);
        item.setSelected(selected); item.setBackground(surface(selected ? ACCENT : BG, 10)); item.setTextColor(selected ? Color.WHITE : INK);
        return item;
    }
    private LinearLayout.LayoutParams featureCell() {
        LinearLayout.LayoutParams cell = new LinearLayout.LayoutParams(0, dp(52), 1); cell.setMargins(dp(2), dp(2), dp(2), dp(2)); return cell;
    }
    // Read on every address and title change: the page renames its tab when the
    // server it shows changes, and a full load or a sign-out takes the bridge away.
    // Also when the feature sheet opens, which then runs after the answer.
    private void readBridge() { readBridge(null); }
    private void readBridge(Runnable then) {
        WebView from = web;
        evaluate("const s=window.__sfpanel;return s&&typeof s==='object'?s:null;", result -> {
            if (web != from) return;
            bridgeJson = result; panelNav = PanelNav.parse(result); updateTitle();
            if (then != null) then.run();
        });
    }
    private void updateTitle() {
        if (panelTitle == null || current == null) return;
        panelTitle.setText(PanelNav.title(panelNav == null ? null : panelNav.serverName, current.name(), "/terminal".equals(addressPath), getString(R.string.terminal)));
    }
    private void updateTerminalBar(String url) {
        String path = Uri.parse(url).getPath();
        addressPath = path;
        updateTitle();
        // No bar of the app's own where the page brings its keys.
        if (terminalBar == null) return;
        terminalBar.setVisibility("/terminal".equals(path) ? View.VISIBLE : View.GONE);
        if (terminalBar.getVisibility() != View.VISIBLE) setKeyDockOpen(false);
        shift = false; ctrl = false; alt = false; updateModifiers();
    }
    private void updateModifiers() {
        if (moreKeysButton != null && keyDock != null) moreKeysButton.setText(getString(keyDock.getVisibility() == View.VISIBLE ? R.string.collapse_tools : R.string.keys_short));
        Button[] buttons = {shiftButton, ctrlButton, altButton}; boolean[] values = {shift, ctrl, alt};
        for (int i = 0; i < buttons.length; i++) {
            if (buttons[i] == null) continue;
            buttons[i].setSelected(values[i]); buttons[i].setTextColor(values[i] ? Color.WHITE : INK);
            buttons[i].setBackground(values[i] ? surface(ACCENT, 10) : keyCap());
            if (android.os.Build.VERSION.SDK_INT >= 30) buttons[i].setStateDescription(getString(values[i] ? R.string.modifier_on : R.string.modifier_off));
        }
    }
    private void sendKey(String value) {
        String encoded = TerminalKeys.encode(value, shift, ctrl, alt);
        evaluate(ACTIVE + "if(w?.readyState!==1)return false;w.send(new TextEncoder().encode(" + JSONObject.quote(encoded) + "));return true;",
                result -> { if (!"true".equals(result)) toast(R.string.no_session); });
        shift = false; ctrl = false; alt = false; updateModifiers();
    }
    private void scroll(int pages) {
        evaluate(ACTIVE + "if(!t)return false;" + (pages == 0 ? "e.__fitAddon?.fit();requestAnimationFrame(()=>t.scrollLines(t.buffer.active.length));" : "if(window.__sfpanelScrollTerminal)window.__sfpanelScrollTerminal(e," + pages + "*e.clientHeight);else t.scrollPages(" + pages + ");") + "return true;",
                result -> { if (!"true".equals(result)) toast(R.string.no_session); });
    }

    private void showPageError(int message) {
        pageFailed = true; progress.setVisibility(View.GONE); status.setVisibility(View.VISIBLE); status.setText(message);
        status.setTextColor(0xffc20d1c);
        if (message == R.string.connection_failed) status.append("\n" + getString(R.string.offline_help));
        retryButton.setVisibility(View.VISIBLE);
    }

    private void installEnhancements() {
        if (web == null || current == null || !ServerAddress.sameOrigin(current.address(), web.getUrl())) return;
        try {
            String script;
            try (java.io.InputStream in = getAssets().open("panel.js")) { script = new String(HealthCheck.readBounded(in, 65536), StandardCharsets.UTF_8); }
            AccessibilityManager accessibility = (AccessibilityManager) getSystemService(ACCESSIBILITY_SERVICE);
            web.evaluateJavascript("window.__sfpanelAndroidScreenReader=" + accessibility.isTouchExplorationEnabled()
                    + ";window.__sfpanelAndroidWebInput=" + webInput + ";" + script, null);
        } catch (java.io.IOException e) { toast(R.string.page_failed); }
    }

    private void navigate(String path) {
        if (web == null) return;
        // SPA navigation preserves the xterm session and the tab's sessionStorage.
        evaluate("history.pushState({}, '', " + JSONObject.quote(path) + "); window.dispatchEvent(new PopStateEvent('popstate')); return true;", null);
    }

    private void evaluate(String body, ValueCallback<String> callback) {
        if (web == null || current == null || !ServerAddress.sameOrigin(current.address(), web.getUrl())) { if (callback != null) callback.onReceiveValue("null"); return; }
        String guard = "if(location.origin!==" + JSONObject.quote(current.address()) + ")return null;";
        web.evaluateJavascript("(()=>{" + guard + body + "})()", callback);
    }

    private static final String ACTIVE = "const e=document.querySelector('[data-terminal-session=active]');const t=e?.__termRef?.current;const w=e?.__wsRef?.current;";

    private void showTools() {
        String path = web == null || web.getUrl() == null ? "" : Uri.parse(web.getUrl()).getPath();
        if (!"/terminal".equals(path)) {
            new AlertDialog.Builder(this).setTitle(R.string.page_tools)
                    .setItems(new String[]{getString(R.string.options), getString(R.string.reload)}, (d, which) -> { if (which == 0) showOptions(); else if (web != null) web.reload(); }).show();
            return;
        }
        // One page, one menu: /terminal is the AI workspace since v0.76.0, so
        // the tools panel and the session actions belong to it.
        // The key dock is the app's own bar's; a page with its own keys has none.
        int[] labels = webInput
                ? new int[]{R.string.ai_setup, R.string.session_actions, R.string.show_keyboard, R.string.paste_prompt,
                        R.string.read_output, R.string.search_output, R.string.options, R.string.reload}
                : new int[]{R.string.ai_setup, R.string.session_actions, R.string.show_keyboard, R.string.paste_prompt,
                        R.string.read_output, R.string.search_output, R.string.terminal_controls, R.string.options, R.string.reload};
        String[] names = java.util.Arrays.stream(labels).mapToObj(this::getString).toArray(String[]::new);
        new AlertDialog.Builder(this).setTitle(R.string.coding_tools).setItems(names, (d, which) -> {
            int chosen = labels[which];
                if (chosen == R.string.ai_setup) evaluate("document.documentElement.toggleAttribute('data-ai-tools-open');window.dispatchEvent(new Event('resize'));return true;", null);
                // The header menu is the documented hook and the only one a
                // phone has: the rail renders on wide screens only, and the
                // phone's copy sits in a drawer that is unmounted while
                // closed, so [role=tab] never matches on a device. The header
                // button is a Radix trigger, which opens on pointerdown and
                // binds no click handler at all — click() alone is a silent
                // no-op, so it is kept only for an element that is not one
                // (no data-state), where it would be the right gesture.
                // Finding the button is the answer to "is there a session":
                // the panel renders it only for an active one. Its open state
                // lands a render later, so it is not what we report. The
                // rail's context menu stays as the wide-screen path, and the
                // only path on panels older than the header hook.
                else if (chosen == R.string.session_actions) evaluate("const m=document.querySelector('[data-session-menu]');"
                        + "if(m){const b=m.getBoundingClientRect();"
                        + "m.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,composed:true,button:0,buttons:1,pointerId:1,pointerType:'touch',isPrimary:true,clientX:b.x+b.width/2,clientY:b.y+b.height/2}));"
                        + "if(!('state' in m.dataset))m.click();"
                        + "return true;}"
                        + "const tab=document.querySelector('[role=tab][aria-selected=true]');if(!tab)return false;"
                        + "const r=tab.getBoundingClientRect();tab.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,clientX:r.x+r.width/2,clientY:r.bottom}));return true;",
                        result -> { if (!"true".equals(result)) toast(R.string.no_session); });
                else if (chosen == R.string.show_keyboard) {
                    WebView target = web;
                    // The menu window must release focus before the WebView
                    // becomes the IME target; otherwise Show keyboard is ignored.
                    if (target != null) target.postDelayed(() -> {
                        if (web != target) return;
                        target.requestFocus();
                        evaluate(ACTIVE + "if(!t)return false;t.focus();return true;", result -> {
                            if (!"true".equals(result)) toast(R.string.no_session);
                            else if (web == target) ((InputMethodManager) getSystemService(INPUT_METHOD_SERVICE)).showSoftInput(target, InputMethodManager.SHOW_IMPLICIT);
                        });
                    }, 200);
                }
                else if (chosen == R.string.paste_prompt) {
                    ClipboardManager clipboard = (ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
                    ClipData clip = clipboard.getPrimaryClip();
                    String text = clip != null && clip.getItemCount() > 0 ? clip.getItemAt(0).coerceToText(this).toString() : "";
                    if (webInput) pasteIntoComposer(text); else compose(text);
                }
                else if (chosen == R.string.read_output) readOutput();
                else if (chosen == R.string.search_output) searchOutput();
                else if (chosen == R.string.terminal_controls) showKeypad();
                else if (chosen == R.string.options) showOptions();
                else if (chosen == R.string.reload && web != null) web.reload();
        }).show();
    }

    // The page's composer takes the clipboard's text (its element's __compose)
    // and the keyboard. The app's clipboard read works on a plain-HTTP panel,
    // where the page's own does not.
    private void pasteIntoComposer(String text) {
        WebView target = web;
        if (target == null) return;
        // After the menu window has let go of the focus, as "show keyboard" waits.
        target.postDelayed(() -> {
            if (web != target) return;
            target.requestFocus();
            evaluate("const a=document.querySelector('[data-terminal-input]');if(!a||!a.__compose)return false;a.__compose(" + JSONObject.quote(text) + ");return true;", result -> {
                if (!"true".equals(result)) toast(R.string.no_session);
                else if (web == target) ((InputMethodManager) getSystemService(INPUT_METHOD_SERVICE)).showSoftInput(target, InputMethodManager.SHOW_IMPLICIT);
            });
        }, 200);
    }

    private void compose(String initial) {
        EditText input = new EditText(this); input.setTextSize(18 * readingScale()); input.setText(initial);
        input.setGravity(Gravity.TOP); input.setMinLines(4); input.setMaxLines(10); input.setPadding(dp(20), dp(12), dp(20), dp(12));
        input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
        input.setHint(R.string.prompt_hint); input.setContentDescription(getString(R.string.compose_prompt));
        // Draft is kept in memory only. Pasting never adds Enter; the user submits in the terminal.
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle(R.string.compose_prompt).setMessage(R.string.prompt_help)
                .setView(input).setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.insert_prompt, null).create();
        dialog.setOnShowListener(d -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            String value = input.getText().toString(); if (value.isEmpty()) return;
            evaluate(ACTIVE + "if(!t||w?.readyState!==1)return false;t.paste(" + JSONObject.quote(value) + ");return true;", result -> {
                if ("true".equals(result)) { dialog.dismiss(); toast(R.string.prompt_inserted); }
                else toast(R.string.no_session);
            });
        }));
        dialog.show(); input.requestFocus();
        dialog.getWindow().setSoftInputMode(android.view.WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE | android.view.WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
    }

    // Panels since v0.78.3 open the output as selectable text themselves — from a
    // long press on the terminal or this menu — the same view a phone's browser
    // gets, so the app hands the request over. Older panels get the reader below.
    private void readOutput() {
        evaluate("if(!document.querySelector('[data-select-text]'))return false;"
                + "window.dispatchEvent(new Event('sfpanel:select-text'));return true;",
                result -> { if (!"true".equals(result)) readOutputNative(); });
    }

    // A line the terminal wrapped at its width is joined back to the row before
    // it, as the panel's view does, so a copied command or path has no break in
    // the middle; the empty rows below the last output are dropped. Every row is
    // read with trimRight, which drops only cells nothing was written to: a
    // double-width character that did not fit leaves one, and keeping it put a
    // space into the middle of a Korean path.
    private static final String OUTPUT_TEXT = "if(!t)return null;const b=t.buffer.active;const s=[];"
            + "for(let i=Math.max(0,b.length-500);i<b.length;i++){const l=b.getLine(i);if(!l)continue;"
            + "const x=l.translateToString(true);if(l.isWrapped&&s.length)s[s.length-1]+=x;else s.push(x);}"
            + "while(s.length&&!s[s.length-1].trim())s.pop();return s.join('\\n');";

    private void readOutputNative() {
        evaluate(ACTIVE + OUTPUT_TEXT, result -> {
            String output = decode(result); if (output == null) { toast(R.string.no_session); return; }
            ScrollView scroll = new ScrollView(this); TextView content = text(output, 16, INK, false);
            content.setPadding(dp(20), dp(12), dp(20), dp(12)); content.setTextIsSelectable(true); scroll.addView(content);
            new AlertDialog.Builder(this).setTitle(R.string.read_output).setView(scroll).setNegativeButton(R.string.close, null)
                    .setPositiveButton(R.string.copy_output, (d, w) -> {
                        ((ClipboardManager) getSystemService(CLIPBOARD_SERVICE)).setPrimaryClip(ClipData.newPlainText("SFPanel", output)); toast(R.string.output_copied);
                    }).show();
            // Open on the latest output, where the thing worth copying usually is.
            scroll.post(() -> scroll.fullScroll(View.FOCUS_DOWN));
        });
    }

    private void searchOutput() {
        EditText input = new EditText(this); input.setSingleLine(true); input.setTextSize(18 * readingScale()); input.setHint(R.string.search_output);
        input.setContentDescription(getString(R.string.search_output)); input.setPadding(dp(20), dp(12), dp(20), dp(12));
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle(R.string.search_output).setView(input)
                .setNegativeButton(R.string.close, null).setNeutralButton(R.string.previous_match, null).setPositiveButton(R.string.next_match, null).create();
        dialog.setOnShowListener(d -> {
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> find(input.getText().toString(), false));
            dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(v -> find(input.getText().toString(), true));
        }); dialog.show();
    }
    private void find(String query, boolean previous) {
        if (query.isEmpty()) return;
        evaluate(ACTIVE + "return e?.__searchAddon?." + (previous ? "findPrevious" : "findNext") + "(" + JSONObject.quote(query) + ")||false;",
                result -> { if (!"true".equals(result)) toast(R.string.no_match); });
    }

    private void showOptions() {
        String[] options = { getString(R.string.reading_size), getString(R.string.start_page), getString(R.string.privacy), getString(R.string.clear_data), getString(R.string.check_updates), getString(R.string.auto_updates) };
        new AlertDialog.Builder(this).setTitle(R.string.options).setItems(options, (d, which) -> {
            if (which == 0) {
                int[] sizes = {100, 120, 140};
                new AlertDialog.Builder(this).setTitle(R.string.reading_size)
                        .setSingleChoiceItems(new String[]{getString(R.string.standard_size), getString(R.string.large_size), getString(R.string.extra_size)},
                                Math.max(0, (prefs.getInt("readingSize", 100) - 100) / 20), (dialog, index) -> {
                                    prefs.edit().putInt("readingSize", sizes[index]).apply(); dialog.dismiss();
                                    if (web != null) web.getSettings().setTextZoom(Math.round(sizes[index] * getResources().getConfiguration().fontScale)); else showHome();
                                }).setNegativeButton(R.string.close, null).show();
            } else if (which == 1) {
                java.util.List<String> pages = java.util.Arrays.asList(StartPage.HOME, StartPage.TERMINAL, StartPage.DASHBOARD);
                new AlertDialog.Builder(this).setTitle(R.string.start_page)
                        .setSingleChoiceItems(new String[]{getString(R.string.panel_home), getString(R.string.terminal), getString(R.string.dashboard)},
                                pages.indexOf(startPath), (dialog, index) -> {
                                    startPath = pages.get(index); prefs.edit().putString("startPath", startPath).apply(); dialog.dismiss();
                                }).setNegativeButton(R.string.close, null).show();
            } else if (which == 2) new AlertDialog.Builder(this).setTitle(R.string.privacy).setMessage(R.string.privacy_help).setPositiveButton(R.string.close, null).show();
            else if (which == 4) updates.check(true);
            else if (which == 5) new AlertDialog.Builder(this).setTitle(R.string.auto_updates)
                    .setMultiChoiceItems(new String[]{getString(R.string.auto_updates_description)}, new boolean[]{prefs.getBoolean("autoUpdates", true)},
                            (dialog, index, checked) -> prefs.edit().putBoolean("autoUpdates", checked).apply()).setPositiveButton(R.string.close, null).show();
            else new AlertDialog.Builder(this).setTitle(R.string.clear_data).setMessage(R.string.clear_data_message)
                        .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.clear_data, (dialog, w) -> {
                            if (web != null) web.clearCache(true); showHome(); sessions.clear(); WebStorage.getInstance().deleteAllData();
                            CookieManager.getInstance().removeAllCookies(done -> { CookieManager.getInstance().flush(); toast(R.string.data_cleared); });
                        }).show();
        }).show();
    }

    private void externalLink(String target) {
        if (!ServerAddress.isWebLink(target)) return;
        new AlertDialog.Builder(this).setTitle(R.string.external_title).setMessage(getString(R.string.external_message, target))
                .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.continue_action, (d, w) -> {
                    try { startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(target))); } catch (ActivityNotFoundException e) { toast(R.string.no_browser); }
                }).show();
    }
    private void confirmHome() {
        new AlertDialog.Builder(this).setTitle(R.string.leave_title).setMessage(R.string.leave_message)
                .setNegativeButton(R.string.cancel, null).setPositiveButton(R.string.continue_action, (d, w) -> showHome()).show();
    }
    private void goBack() {
        if (web != null && keyDock != null && keyDock.getVisibility() == View.VISIBLE) { setKeyDockOpen(false); return; }
        if (web == null) { finish(); return; }
        // A dialog open in the page closes first, as back closes one anywhere
        // else on Android. It used to navigate the page away underneath it —
        // from the terminal's text view straight off the terminal. The
        // terminal's long-press selection closes on Escape too, so back closes
        // it the same way.
        WebView target = web;
        evaluate(CLOSE_DIALOG, result -> { if (!"true".equals(result) && web == target) pageBack(); });
    }
    private static final String CLOSE_DIALOG = "const d=document.querySelector('[role=dialog][data-state=open],[role=alertdialog][data-state=open],[data-terminal-selection]');"
            + "if(!d)return false;d.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',code:'Escape',bubbles:true,cancelable:true}));return true;";
    private void pageBack() { if (web.canGoBack()) web.goBack(); else confirmHome(); }
    // API 33+ uses OnBackInvokedDispatcher registered in onCreate; this is
    // deliberately only the API 26–32 fallback and has the identical behavior.
    @SuppressLint("GestureBackNavigation")
    @SuppressWarnings("deprecation") @Override public void onBackPressed() { goBack(); }
    @Override public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        if (web != null) { web.getSettings().setTextZoom(Math.round(100 * configuration.fontScale * readingScale())); root.requestApplyInsets(); placeKeys(); }
        else { String name = nameInput.getText().toString(), address = addressInput.getText().toString(); showHome(); nameInput.setText(name); addressInput.setText(address); }
    }
    @Override protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        // Never serialize WebView history, tokens, terminal output or prompt drafts to Activity state.
        if (web == null) { out.putString("draftName", nameInput.getText().toString()); out.putString("draftAddress", addressInput.getText().toString()); }
    }
    @Override protected void onResume() {
        super.onResume(); if (updates != null) updates.resumeInstall(); startPath = StartPage.of(prefs.getString("startPath", null));
        if (web != null) { web.onResume(); evaluate("window.dispatchEvent(new Event('online'));return true;", null); }
    }
    @Override protected void onPause() { if (web != null) web.onPause(); CookieManager.getInstance().flush(); super.onPause(); }
    @Override protected void onDestroy() { generation++; closeWeb(); downloads.close(); updates.close(); worker.shutdownNow(); super.onDestroy(); }
    private void closeWeb() {
        if (panelSession != null) { panelSession.close(); panelSession = null; }
        if (fileCallback != null) { fileCallback.onReceiveValue(null); fileCallback = null; }
        if (web != null) { ((ViewGroup) web.getParent()).removeView(web); web.stopLoading(); web.clearSslPreferences(); web.destroy(); web = null; }
    }
    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (downloads.onResult(request, result, data)) return;
        if (request == PICK_FILES && fileCallback != null) {
            Uri[] uris = null;
            if (result == RESULT_OK && data != null) {
                if (data.getClipData() != null) { ClipData clip = data.getClipData(); uris = new Uri[clip.getItemCount()]; for (int i = 0; i < uris.length; i++) uris[i] = clip.getItemAt(i).getUri(); }
                else if (data.getData() != null) uris = new Uri[]{data.getData()};
            }
            fileCallback.onReceiveValue(uris); fileCallback = null;
        }
    }
    static String decode(String json) { try { Object value = new JSONTokener(json).nextValue(); return value instanceof String ? (String) value : null; } catch (Exception e) { return null; } }
    void toast(int message) { Toast.makeText(this, message, Toast.LENGTH_LONG).show(); }
}
