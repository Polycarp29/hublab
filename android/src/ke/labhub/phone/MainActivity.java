package ke.labhub.phone;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.format.DateUtils;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    private static final int TEXT = 0xFFEFF0F1, MUTED = 0xFFA1A9B1, GREEN = 0xFF2ECC71, ORANGE = 0xFFFF8F2B, RED = 0xFFF2707C, CARD = 0xFF232629;
    private LinearLayout page;
    private boolean busy;

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        ScrollView s = new ScrollView(this);
        page = new LinearLayout(this);
        page.setOrientation(LinearLayout.VERTICAL);
        page.setPadding(dp(20), dp(24), dp(20), dp(32));
        s.addView(page);
        s.setOnApplyWindowInsetsListener((v, i) -> { v.setPadding(0, i.getSystemWindowInsetTop(), 0, i.getSystemWindowInsetBottom()); return i; });
        setContentView(s);
        ReportJob.plan(this);
        ShareService.resume(this);
        if (b == null) link(getIntent());
    }

    @Override protected void onNewIntent(Intent i) { super.onNewIntent(i); link(i); }

    @Override protected void onResume() {
        super.onResume();
        show();
        if (Hub.joined(this) && !busy) check();
        if (wantShare && Build.VERSION.SDK_INT >= 30) {
            wantShare = false;
            if (Environment.isExternalStorageManager()) startShare();
            else new AlertDialog.Builder(this).setTitle("Not allowed yet").setMessage("labhub may not manage all files, so it can't share them. If the switch was grey, open this app's App info, tap the three dots and choose Allow restricted settings.").setPositiveButton("OK", null).show();
        }
    }

    /** A link from labhub's Phones page. Anyone can make one, so ask first. */
    private void link(Intent i) {
        Uri u = i == null ? null : i.getData();
        if (u == null || !Intent.ACTION_VIEW.equals(i.getAction()) || !"labhub".equals(u.getScheme())) return;
        setIntent(new Intent()); // once
        if ("share".equals(u.getHost())) { // from labhub's Phones page, opened on this phone
            if (Hub.joined(this)) askShare();
            return;
        }
        String h = u.getQueryParameter("h"), ca = u.getQueryParameter("c"), code = u.getQueryParameter("t");
        if (h == null || ca == null || code == null) return;
        String[] hubs = h.split(",");
        new AlertDialog.Builder(this).setTitle("Connect to this labhub?")
                .setMessage(Uri.parse(hubs[0]).getHost() + "\n\nIt will be told how safe and healthy this phone is: its Android version, screen lock, battery, storage, kind of network, and apps that came from outside an app store or can see your screen.\n\nIt won't get your messages, photos, location or browsing."
                        + (Hub.joined(this) ? "\n\nThis replaces the labhub you are connected to now." : ""))
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Connect", (d, w) -> run(() -> { Hub.join(this, hubs, ca, code); Hub.report(this); runOnUiThread(() -> ReportJob.plan(this)); }, "Connecting…", true))
                .show();
    }

    private interface Work { void go() throws Exception; }

    private String note = "";
    private void run(Work w, String doing, boolean tell) {
        if (busy) return;
        busy = true;
        note = doing;
        show();
        new Thread(() -> {
            String problem = "";
            try { w.go(); } catch (Exception e) { problem = e.getMessage() == null ? "That did not work." : e.getMessage(); }
            String p = problem;
            runOnUiThread(() -> {
                busy = false;
                note = "";
                if (isFinishing()) return;
                show();
                if (tell && !p.isEmpty()) new AlertDialog.Builder(this).setTitle("Not connected").setMessage(p).setPositiveButton("OK", null).show();
            });
        }).start();
    }

    private void check() { run(() -> Hub.report(this), "Checking…", false); }

    private void show() {
        page.removeAllViews();
        text("labhub", 26, TEXT, true, 0);
        if (!Hub.joined(this)) {
            text(busy ? note : "This phone isn't connected yet.", 16, MUTED, false, 12);
            text("On a computer, open labhub, go to Phones and choose Add a phone. Then scan the code it shows with this phone's camera.", 15, TEXT, false, 12);
            return;
        }
        text(Hub.get(this, "name"), 16, MUTED, false, 2);
        String error = Hub.get(this, "error"), last = Hub.get(this, "last");
        if (busy) text(note, 14, MUTED, false, 14);
        else if (!error.isEmpty()) text(error, 14, ORANGE, false, 14);
        else if (!last.isEmpty()) text("Checked " + DateUtils.getRelativeTimeSpanString(Long.parseLong(last)), 14, GREEN, false, 14);
        share();
        try {
            JSONArray l = new JSONArray(Hub.get(this, "findings").isEmpty() ? "[]" : Hub.get(this, "findings"));
            if (l.length() == 0 && !last.isEmpty()) card("Nothing to worry about", "labhub found no problems on this phone.", GREEN);
            for (int i = 0; i < l.length(); i++) {
                JSONObject f = l.getJSONObject(i);
                String level = f.optString("level");
                card(f.optString("title"), f.optString("text"), "bad".equals(level) ? RED : "warn".equals(level) ? ORANGE : MUTED);
            }
        } catch (Exception e) { /* shown again after the next check */ }
        button("Check now", v -> check());
        button("Disconnect from labhub", v -> new AlertDialog.Builder(this).setTitle("Disconnect?").setMessage("This phone stops reporting. To take it off labhub's list too, remove it there.")
                .setNegativeButton("Cancel", null).setPositiveButton("Disconnect", (d, w) -> { ShareService.stop(this); Hub.forget(this); ReportJob.plan(this); show(); }).show());
    }

    private boolean wantShare; // once Android allows it

    /** Lets labhub open the phone's files, until it is turned off or has not been used for an hour. */
    private void share() {
        if (Build.VERSION.SDK_INT < 30) return;
        if (ShareService.running) {
            card("Sharing this phone's files", "The owners of your labhub can open, add and delete files in its shared storage. " + ("always".equals(Hub.get(this, "share_mode")) ? "It goes on until you stop it." : "It stops by itself after an hour without use."), ORANGE);
            if (!getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(getPackageName())) {
                card("It stops when the phone locks", "Android puts apps to sleep to save the battery. Allow labhub to go on.", RED);
                button("Keep it running when locked", v -> battery());
            } else if (fussy() && Hub.get(this, "maker_ok").isEmpty()) {
                card("One more thing on this phone", "Its maker also closes apps by itself. In the settings that open, choose Battery usage, and turn on Allow background activity and Allow auto launch, as far as they are there.", ORANGE);
                button("Open the settings", v -> startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
                button("I have done that", v -> { Hub.set(this, "maker_ok", "1"); show(); });
            }
            button("Stop sharing files", v -> { ShareService.stop(this); page.postDelayed(this::show, 400); });
        } else {
            button("Share this phone's files", v -> askShare());
        }
    }

    private void askShare() {
        if (Build.VERSION.SDK_INT < 30 || ShareService.running) return;
        boolean allowed = Environment.isExternalStorageManager();
        new AlertDialog.Builder(this).setTitle("Share this phone's files?")
                .setMessage("The owners of your labhub will be able to open, add and delete files in this phone's shared storage: photos, downloads and documents.\n\nUntil I stop it also works with the phone locked, and uses more battery."
                        + (allowed ? "" : "\n\nAndroid now asks whether labhub may manage all files. Turn that on, then come back here."))
                .setNegativeButton("Cancel", null).setNeutralButton("For an hour", (d, w) -> share("hour", allowed)).setPositiveButton("Until I stop it", (d, w) -> share("always", allowed)).show();
    }

    private void share(String mode, boolean allowed) {
                    Hub.set(this, "share_mode", mode);
                    if (allowed) { startShare(); return; }
                    wantShare = true;
                    try {
                        startActivity(new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, Uri.parse("package:" + getPackageName())));
                    } catch (Exception e) {
                        try { startActivity(new Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION)); } catch (Exception x) {
                            new AlertDialog.Builder(this).setTitle("Please allow it by hand").setMessage("In Settings, search for All files access, choose labhub and turn it on. Then come back.").setPositiveButton("OK", null).show();
                        }
                    }
    }

    /** Asks Android to let the app run while the phone is locked. */
    private void battery() {
        if (isFinishing()) return;
        try {
            startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:" + getPackageName())));
        } catch (Exception e) {
            try { startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)); } catch (Exception x) { /* the card says what to do */ }
        }
    }

    /** Makers whose phones close apps on top of what Android does. */
    private static boolean fussy() {
        return java.util.Arrays.asList("oppo", "realme", "oneplus", "xiaomi", "redmi", "poco", "vivo", "huawei", "honor", "tecno", "infinix", "itel", "samsung").contains(Build.MANUFACTURER.toLowerCase(java.util.Locale.ROOT));
    }

    private void startShare() {
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission("android.permission.POST_NOTIFICATIONS") != PackageManager.PERMISSION_GRANTED) requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 1);
        startForegroundService(new Intent(this, ShareService.class));
        page.postDelayed(this::show, 700);
        if ("always".equals(Hub.get(this, "share_mode")) && !getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(getPackageName())) page.postDelayed(this::battery, 1200);
    }

    private int dp(int n) { return Math.round(n * getResources().getDisplayMetrics().density); }

    private TextView text(String s, int size, int color, boolean bold, int gap) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(size);
        t.setTextColor(color);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setPadding(0, dp(gap), 0, 0);
        page.addView(t);
        return t;
    }

    private void card(String title, String body, int color) {
        LinearLayout c = new LinearLayout(this);
        c.setOrientation(LinearLayout.VERTICAL);
        c.setPadding(dp(16), dp(14), dp(16), dp(14));
        GradientDrawable g = new GradientDrawable();
        g.setColor(CARD);
        g.setCornerRadius(dp(8));
        c.setBackground(g);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(-1, -2);
        p.topMargin = dp(12);
        page.addView(c, p);
        LinearLayout was = page;
        page = c;
        text(title, 16, color, true, 0);
        text(body, 14, TEXT, false, 4);
        page = was;
    }

    private void button(String label, View.OnClickListener l) {
        Button b = new Button(this);
        b.setText(label);
        b.setAllCaps(false);
        b.setEnabled(!busy);
        b.setOnClickListener(l);
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(-1, dp(52));
        p.topMargin = dp(14);
        page.addView(b, p);
    }
}
