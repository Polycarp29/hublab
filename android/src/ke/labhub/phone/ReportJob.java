package ke.labhub.phone;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;

/** Reports now and then, when Android lets it: about every 15 minutes, less often while the phone sleeps. */
public final class ReportJob extends JobService {
    static void plan(Context c) {
        JobScheduler s = c.getSystemService(JobScheduler.class);
        if (!Hub.joined(c)) { s.cancelAll(); return; }
        if (s.getPendingJob(1) != null) return;
        s.schedule(new JobInfo.Builder(1, new ComponentName(c, ReportJob.class)).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY).setPeriodic(15 * 60 * 1000L).setPersisted(true).build());
    }

    @Override public boolean onStartJob(JobParameters p) {
        new Thread(() -> {
            try { Hub.report(this); } catch (Hub.Removed e) { getSystemService(JobScheduler.class).cancelAll(); } catch (Exception e) { /* next time */ }
            ShareService.resume(this);
            jobFinished(p, false);
        }).start();
        return true;
    }

    @Override public boolean onStopJob(JobParameters p) { return false; }
}
