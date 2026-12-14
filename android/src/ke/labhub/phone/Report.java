package ke.labhub.phone;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.ActivityManager;
import android.app.KeyguardManager;
import android.app.admin.DevicePolicyManager;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.wifi.WifiManager;
import android.os.BatteryManager;
import android.os.Build;
import android.os.Environment;
import android.os.StatFs;
import android.provider.Settings;
import android.view.accessibility.AccessibilityManager;

import org.json.JSONArray;
import org.json.JSONObject;

import java.net.InetAddress;
import java.security.KeyStore;
import java.security.cert.X509Certificate;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;

/** What the hub is told. No names of ordinary apps, no messages, no places, no browsing. */
final class Report {
    private interface Look { void look() throws Exception; }

    /** Phones differ: what one won't tell is left out. */
    private static void attempt(Look l) { try { l.look(); } catch (Exception | LinkageError e) { /* left out */ } }

    static String model() {
        String maker = Build.MANUFACTURER, model = Build.MODEL;
        return model.toLowerCase().startsWith(maker.toLowerCase()) ? model : maker + " " + model;
    }

    static JSONObject make(Context c) throws Exception {
        JSONObject r = new JSONObject();
        r.put("app", "0.5.0").put("model", model()).put("android", Build.VERSION.RELEASE).put("sdk", Build.VERSION.SDK_INT).put("patch", Build.VERSION.SECURITY_PATCH);

        attempt(() -> {
            Intent b = c.registerReceiver(null, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
            r.put("battery", 100 * b.getIntExtra(BatteryManager.EXTRA_LEVEL, 0) / Math.max(1, b.getIntExtra(BatteryManager.EXTRA_SCALE, 100)));
            r.put("charging", b.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0);
            r.put("battery_temp", b.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0) / 10.0);
        });
        attempt(() -> {
            StatFs s = new StatFs(Environment.getDataDirectory().getPath());
            r.put("storage_total", s.getTotalBytes()).put("storage_free", s.getAvailableBytes());
        });
        attempt(() -> {
            ActivityManager.MemoryInfo m = new ActivityManager.MemoryInfo();
            c.getSystemService(ActivityManager.class).getMemoryInfo(m);
            r.put("mem_total", m.totalMem).put("mem_free", m.availMem);
        });
        attempt(() -> r.put("locked", c.getSystemService(KeyguardManager.class).isDeviceSecure()));
        attempt(() -> {
            int e = c.getSystemService(DevicePolicyManager.class).getStorageEncryptionStatus();
            if (e != DevicePolicyManager.ENCRYPTION_STATUS_UNSUPPORTED) r.put("encrypted", e >= DevicePolicyManager.ENCRYPTION_STATUS_ACTIVE);
        });
        attempt(() -> r.put("adb", Settings.Global.getInt(c.getContentResolver(), Settings.Global.ADB_ENABLED, 0) != 0));
        attempt(() -> r.put("developer", Settings.Global.getInt(c.getContentResolver(), Settings.Global.DEVELOPMENT_SETTINGS_ENABLED, 0) != 0));
        attempt(() -> {
            // Certificates someone added: whoever made them could read encrypted traffic.
            JSONArray added = new JSONArray();
            KeyStore ks = KeyStore.getInstance("AndroidCAStore");
            ks.load(null);
            for (String a : Collections.list(ks.aliases())) {
                if (a.startsWith("user:") && added.length() < 20) added.put(((X509Certificate) ks.getCertificate(a)).getSubjectX500Principal().getName());
            }
            r.put("user_cas", added);
        });
        attempt(() -> r.put("files_allowed", Build.VERSION.SDK_INT >= 30 && Environment.isExternalStorageManager()).put("share_error", Hub.get(c, "share_error")));
        attempt(() -> r.put("unrestricted", c.getSystemService(android.os.PowerManager.class).isIgnoringBatteryOptimizations(c.getPackageName())));
        attempt(() -> network(c, r));
        attempt(() -> apps(c, r));
        return r;
    }

    private static void network(Context c, JSONObject r) throws Exception {
        ConnectivityManager cm = c.getSystemService(ConnectivityManager.class);
        Network n = cm.getActiveNetwork();
        NetworkCapabilities k = cm.getNetworkCapabilities(n);
        if (k == null) return;
        boolean wifi = k.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        r.put("vpn", k.hasTransport(NetworkCapabilities.TRANSPORT_VPN));
        r.put("network", wifi ? "wifi" : k.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) ? "mobile" : "other");
        LinkProperties l = cm.getLinkProperties(n);
        if (l != null) {
            if (l.getHttpProxy() != null && l.getHttpProxy().getHost() != null) r.put("proxy", l.getHttpProxy().getHost());
            JSONArray dns = new JSONArray();
            for (InetAddress a : l.getDnsServers()) dns.put(a.getHostAddress());
            r.put("dns", dns);
            if (Build.VERSION.SDK_INT >= 28) r.put("private_dns", l.isPrivateDnsActive());
        }
        if (wifi && Build.VERSION.SDK_INT >= 31) {
            int s = c.getApplicationContext().getSystemService(WifiManager.class).getConnectionInfo().getCurrentSecurityType();
            r.put("wifi", s == 0 ? "open" : s == 1 ? "wep" : s == 6 ? "owe" : s >= 2 && s <= 5 || s == 9 || s >= 11 ? "protected" : "");
        }
    }

    // Shops, and the programs phone makers put on.
    private static final Set<String> SHOPS = new HashSet<>(Arrays.asList("com.android.vending", "com.google.android.feedback", "com.sec.android.app.samsungapps", "com.amazon.venezia", "com.xiaomi.mipicks", "com.xiaomi.market", "com.huawei.appmarket", "com.transsnet.store", "com.heytap.market", "com.oppo.market", "com.vivo.appstore", "com.hihonor.appmarket", "org.fdroid.fdroid"));

    private static void apps(Context c, JSONObject r) throws Exception {
        PackageManager pm = c.getPackageManager();
        Set<String> watching = new HashSet<>(), admins = new HashSet<>(), reading = new HashSet<>();
        attempt(() -> {
            for (AccessibilityServiceInfo a : c.getSystemService(AccessibilityManager.class).getEnabledAccessibilityServiceList(AccessibilityServiceInfo.FEEDBACK_ALL_MASK)) {
                watching.add(a.getResolveInfo().serviceInfo.packageName);
            }
        });
        attempt(() -> {
            List<ComponentName> l = c.getSystemService(DevicePolicyManager.class).getActiveAdmins();
            if (l != null) for (ComponentName a : l) admins.add(a.getPackageName());
        });
        attempt(() -> {
            String s = Settings.Secure.getString(c.getContentResolver(), "enabled_notification_listeners");
            if (s != null) for (String x : s.split(":")) reading.add(x.split("/")[0]);
        });
        JSONArray risky = new JSONArray();
        int total = 0, outside = 0;
        for (PackageInfo p : pm.getInstalledPackages(PackageManager.GET_PERMISSIONS)) {
            ApplicationInfo a = p.applicationInfo;
            if (a == null || (a.flags & (ApplicationInfo.FLAG_SYSTEM | ApplicationInfo.FLAG_UPDATED_SYSTEM_APP)) != 0 || p.packageName.equals(c.getPackageName())) continue;
            total++;
            String from = from(pm, p.packageName);
            boolean shop = SHOPS.contains(from) || from.isEmpty() && cameWithPhone(pm, p);
            if (!shop) outside++;
            JSONArray can = new JSONArray();
            if (watching.contains(p.packageName)) can.put("screen");
            if (admins.contains(p.packageName)) can.put("admin");
            if (reading.contains(p.packageName)) can.put("notifications");
            if (granted(p, "android.permission.READ_SMS") || granted(p, "android.permission.RECEIVE_SMS")) can.put("sms");
            // Only apps that came from outside a shop, or that can see the whole screen.
            boolean tell = !shop || watching.contains(p.packageName);
            if (tell && risky.length() < 60) risky.put(new JSONObject().put("name", String.valueOf(pm.getApplicationLabel(a))).put("id", p.packageName).put("shop", shop).put("can", can));
        }
        r.put("apps", total).put("outside", outside).put("risky", risky);
    }

    private static String from(PackageManager pm, String id) {
        try {
            String s = Build.VERSION.SDK_INT >= 30 ? pm.getInstallSourceInfo(id).getInstallingPackageName() : pm.getInstallerPackageName(id);
            return s == null ? "" : s;
        } catch (Exception e) {
            return "";
        }
    }

    /** Apps the maker put on that can be uninstalled don't count as the system's. Nobody installed them, at a time when the phone was first set up. */
    private static boolean cameWithPhone(PackageManager pm, PackageInfo p) {
        if (Build.VERSION.SDK_INT < 33) return false;
        try {
            return pm.getInstallSourceInfo(p.packageName).getPackageSource() == android.content.pm.PackageInstaller.PACKAGE_SOURCE_UNSPECIFIED
                    && pm.getInstallSourceInfo(p.packageName).getInitiatingPackageName() == null;
        } catch (Exception e) {
            return false;
        }
    }

    private static boolean granted(PackageInfo p, String permission) {
        if (p.requestedPermissions == null || p.requestedPermissionsFlags == null) return false;
        for (int i = 0; i < p.requestedPermissions.length; i++) {
            if (permission.equals(p.requestedPermissions[i])) return (p.requestedPermissionsFlags[i] & PackageInfo.REQUESTED_PERMISSION_GRANTED) != 0;
        }
        return false;
    }
}
