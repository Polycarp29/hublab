package ke.labhub.phone;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.media.ThumbnailUtils;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Environment;
import android.os.IBinder;
import android.os.PowerManager;
import android.provider.MediaStore;
import android.util.Size;
import android.webkit.MimeTypeMap;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import javax.net.ssl.HttpsURLConnection;

/** Lets the hub open this phone's shared storage, while the person wants it to. */
public final class ShareService extends Service {
    static volatile boolean running;
    private static final long IDLE = 60 * 60 * 1000L;

    private volatile boolean stop;
    private volatile long used;
    private ExecutorService workers;
    private PowerManager.WakeLock awake;
    private WifiManager.WifiLock wifi;

    @Override public IBinder onBind(Intent i) { return null; }

    @Override public int onStartCommand(Intent i, int flags, int id) {
        if (i != null && "stop".equals(i.getAction())) { end(); return START_NOT_STICKY; }
        if (i != null && i.hasExtra("mode")) Hub.set(this, "share_mode", i.getStringExtra("mode"));
        always = "always".equals(Hub.get(this, "share_mode"));
        if (running) return always ? START_STICKY : START_NOT_STICKY;
        if (Build.VERSION.SDK_INT < 30 || !Hub.joined(this)) { stopSelf(); return START_NOT_STICKY; }
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel("share", "File sharing", NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent end = PendingIntent.getService(this, 1, new Intent(this, ShareService.class).setAction("stop"), PendingIntent.FLAG_IMMUTABLE);
        Notification n = new Notification.Builder(this, "share").setSmallIcon(android.R.drawable.stat_sys_upload).setContentTitle("labhub can open this phone's files")
                .setContentText("Press Stop when you are done.").setContentIntent(open).setOngoing(true)
                .addAction(new Notification.Action.Builder(null, "Stop", end).build()).build();
        try {
            startForeground(1, n, Build.VERSION.SDK_INT >= 34 ? ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE : ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
        } catch (RuntimeException e) { // Android won't, such as after six hours in a day
            Hub.set(this, "share_error", String.valueOf(e.getMessage()));
            stopSelf();
            return START_NOT_STICKY;
        }
        if (!Environment.isExternalStorageManager()) { stopSelf(); return START_NOT_STICKY; }
        Hub.set(this, "share_error", "");
        running = true;
        used = System.currentTimeMillis();
        awake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "labhub:share");
        awake.setReferenceCounted(false);
        keepAwake();
        wifi = getApplicationContext().getSystemService(WifiManager.class).createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "labhub:share");
        wifi.acquire();
        workers = Executors.newFixedThreadPool(5);
        for (int k = 0; k < 2; k++) new Thread(this::listen).start();
        return always ? START_STICKY : START_NOT_STICKY;
    }

    private volatile boolean always;

    /** Stops for good, rather than until Android lets it run again. */
    private void end() {
        Hub.set(this, "share_mode", "");
        stopSelf();
    }

    static void stop(Context c) {
        Hub.set(c, "share_mode", "");
        c.stopService(new Intent(c, ShareService.class));
    }

    /** Starts again what should be running: Android may have ended it, or the phone was restarted. */
    static void resume(Context c) {
        if (running || !"always".equals(Hub.get(c, "share_mode"))) return;
        try { c.startForegroundService(new Intent(c, ShareService.class)); } catch (RuntimeException e) { /* not allowed from here now */ }
    }

    /** With a lock on the screen the phone goes to sleep; not while somebody is using this, or for the hour it was asked for. */
    private void keepAwake() { awake.acquire(always ? 10 * 60 * 1000L : IDLE + 60000); }

    /** Android allows this six hours a day. */
    @Override public void onTimeout(int id, int type) {
        Hub.set(this, "share_error", "Android allows this for six hours a day, and they are used up.");
        stopSelf();
    }

    @Override public void onDestroy() {
        stop = true;
        running = false;
        if (workers != null) workers.shutdownNow();
        if (awake != null && awake.isHeld()) awake.release();
        if (wifi != null && wifi.isHeld()) wifi.release();
        new Thread(() -> { try { Hub.ask(getApplicationContext(), "/api/v1/phone/files/wait", new JSONObject().put("stop", true)); } catch (Exception e) { /* it notices by itself */ } }).start();
        super.onDestroy();
    }

    private void listen() {
        while (!stop) {
            if (!always && System.currentTimeMillis() - used > IDLE) { end(); return; }
            try {
                JSONObject job = Hub.ask(this, "/api/v1/phone/files/wait", new JSONObject());
                if (stop) return;
                if (!job.has("id")) continue;
                used = System.currentTimeMillis();
                keepAwake();
                workers.execute(() -> work(job));
            } catch (Hub.Removed e) {
                stopSelf();
                return;
            } catch (Exception e) {
                try { Thread.sleep(3000); } catch (InterruptedException x) { return; }
            }
        }
    }

    private static final class Refused extends IOException {
        final int code;
        Refused(int code, String msg) { super(msg); this.code = code; }
    }

    private void work(JSONObject job) {
        String id = job.optString("id");
        JSONObject out = new JSONObject();
        try {
            try {
                File f = find(job.optString("path"));
                switch (job.optString("op")) {
                    case "list": list(f, out); break;
                    case "size":
                        if (!f.isFile()) throw new Refused(404, "no such file");
                        out.put("size", f.length());
                        break;
                    case "get": send(id, f, job.optLong("offset"), job.optLong("length")); break;
                    case "media": media(out); break;
                    case "thumb": thumb(id, f, Math.min(2048, Math.max(64, job.optInt("px", 320)))); break;
                    case "put": save(id, f, job.optLong("size", -1), job.optBoolean("overwrite")); break;
                    case "delete":
                        if (f.equals(root())) throw new Refused(400, "that can't be deleted");
                        if (f.isDirectory() && f.list() != null && f.list().length > 0) throw new Refused(422, "the folder isn't empty");
                        if (!f.delete()) throw new Refused(422, "the phone didn't let it be deleted");
                        break;
                    default: throw new Refused(422, "the app is too old for this: get the newest one");
                }
            } catch (Refused e) {
                out.put("error", e.getMessage()).put("code", e.code);
            } catch (Exception e) {
                out.put("error", e.getMessage() == null ? "that did not work on the phone" : e.getMessage()).put("code", 500);
            }
            Hub.ask(this, "/api/v1/phone/job/" + id + "/done", out);
        } catch (Exception e) { /* the hub is gone, or wants it no more */ }
        used = System.currentTimeMillis();
    }

    private static File root() throws IOException { return Environment.getExternalStorageDirectory().getCanonicalFile(); }

    /** What a path of the hub's stands for here: shared storage, nothing else, whatever links may say. */
    private static File find(String path) throws IOException {
        if (!path.equals("/sdcard") && !path.startsWith("/sdcard/")) throw new Refused(400, "only shared storage");
        File f = new File(root(), path.substring("/sdcard".length())).getCanonicalFile();
        if (!f.equals(root()) && !f.getPath().startsWith(root().getPath() + "/")) throw new Refused(400, "only shared storage");
        return f;
    }

    private static void list(File dir, JSONObject out) throws Exception {
        File[] all = dir.listFiles();
        if (all == null) throw new Refused(422, dir.isDirectory() ? "Android keeps this folder to itself" : "can't open that folder");
        JSONArray a = new JSONArray();
        for (File f : all) {
            if (a.length() >= 5000) break;
            a.put(new JSONObject().put("name", f.getName()).put("dir", f.isDirectory()).put("size", f.isFile() ? f.length() : 0).put("mtime", f.lastModified() / 1000));
        }
        out.put("files", a);
    }

    private void send(String id, File f, long offset, long length) throws Exception {
        if (!f.isFile()) throw new Refused(404, "no such file");
        long size = f.length() - offset;
        if (offset < 0 || size < 0) throw new Refused(416, "the file is shorter than that");
        if (length > 0) size = Math.min(size, length);
        try (FileInputStream in = new FileInputStream(f)) {
            in.getChannel().position(offset);
            push(id, in, size);
        }
    }

    /** Sends the hub what it waits for. */
    private void push(String id, InputStream in, long size) throws Exception {
        HttpsURLConnection u = Hub.connect(this, "/api/v1/phone/job/" + id + "/files/content");
        boolean fine = false;
        try {
            u.setRequestMethod("PUT");
            u.setDoOutput(true);
            u.setRequestProperty("Content-Type", "application/octet-stream");
            u.setReadTimeout(120000);
            u.setFixedLengthStreamingMode(size);
            try (OutputStream o = u.getOutputStream()) { copy(in, o, size); }
            if (u.getResponseCode() != 200) throw new IOException("labhub stopped it");
            Hub.read(u.getInputStream());
            fine = true;
        } finally {
            if (!fine) u.disconnect();
        }
    }

    /** What the phone's gallery knows of, newest first. */
    private void media(JSONObject out) throws Exception {
        JSONArray a = new JSONArray();
        String root = root().getPath();
        String[] cols = {"_data", "media_type", "_size", "date_modified", "datetaken", "duration", "bucket_display_name", "title", "artist"};
        try (Cursor c = getContentResolver().query(MediaStore.Files.getContentUri("external"), cols, "media_type IN (1,2,3)", null, "date_modified DESC")) {
            while (c != null && c.moveToNext() && a.length() < 2500) {
                String path = c.getString(0);
                if (path == null || !path.startsWith(root + "/")) continue;
                int kind = c.getInt(1);
                long taken = c.getLong(4) / 1000;
                JSONObject m = new JSONObject().put("path", "/sdcard" + path.substring(root.length())).put("kind", kind == 1 ? "image" : kind == 3 ? "video" : "audio")
                        .put("size", c.getLong(2)).put("mtime", taken > 0 ? taken : c.getLong(3)).put("album", c.getString(6));
                if (kind != 1) m.put("secs", c.getLong(5) / 1000);
                if (kind == 2) m.put("title", c.getString(7)).put("artist", c.getString(8));
                a.put(m);
            }
        }
        out.put("media", a);
    }

    private void thumb(String id, File f, int px) throws Exception {
        if (!f.isFile()) throw new Refused(404, "no such file");
        String n = f.getName(), type = MimeTypeMap.getSingleton().getMimeTypeFromExtension(n.substring(n.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT));
        if (type == null) type = "";
        Size size = new Size(px, px);
        Bitmap b;
        try {
            b = type.startsWith("video/") ? ThumbnailUtils.createVideoThumbnail(f, size, null) : type.startsWith("audio/") ? ThumbnailUtils.createAudioThumbnail(f, size, null) : ThumbnailUtils.createImageThumbnail(f, size, null);
        } catch (IOException e) {
            throw new Refused(422, "there is no picture of that");
        }
        ByteArrayOutputStream o = new ByteArrayOutputStream();
        b.compress(Bitmap.CompressFormat.JPEG, px > 800 ? 88 : 78, o);
        b.recycle();
        push(id, new ByteArrayInputStream(o.toByteArray()), o.size());
    }

    private void save(String id, File f, long size, boolean overwrite) throws Exception {
        if (f.isDirectory() || f.exists() && !overwrite) throw new Refused(409, "there is already something with that name");
        File dir = f.getParentFile();
        if (dir == null || !dir.isDirectory()) throw new Refused(404, "no such folder");
        File tmp = new File(dir, ".labhub-" + id + ".part");
        HttpsURLConnection u = Hub.connect(this, "/api/v1/phone/job/" + id + "/files/content");
        try {
            u.setReadTimeout(120000);
            if (u.getResponseCode() != 200) throw new IOException("labhub stopped it");
            try (InputStream in = u.getInputStream(); FileOutputStream o = new FileOutputStream(tmp)) {
                copy(in, o, Long.MAX_VALUE);
                o.getFD().sync();
            }
            if (size >= 0 && tmp.length() != size) throw new IOException("the file didn't arrive whole");
            if (f.exists() && !overwrite) throw new Refused(409, "there is already something with that name");
            if (!tmp.renameTo(f)) throw new IOException("the phone didn't let it be saved there");
            android.media.MediaScannerConnection.scanFile(this, new String[]{f.getPath()}, null, null); // so that Gallery and others see it
        } finally {
            tmp.delete();
            u.disconnect();
        }
    }

    private void copy(InputStream in, OutputStream out, long most) throws IOException {
        byte[] b = new byte[64 << 10];
        long left = most;
        for (int n; left > 0 && (n = in.read(b, 0, (int) Math.min(b.length, left))) > 0; left -= n) {
            if (stop) throw new IOException("sharing was turned off");
            used = System.currentTimeMillis();
            out.write(b, 0, n);
        }
    }
}
