package io.github.taosama.collie.ui

import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.core.net.toUri
import androidx.lifecycle.lifecycleScope
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.R
import kotlinx.coroutines.launch

class RouteActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val route = Routes.route(intent)
        val scope = Routes.expectedScope(intent)
        val runtime = (application as CollieApplication).runtime
        lifecycleScope.launch {
            runtime.awaitReady()
            val state = runtime.state.value
            if (route != null && state.origin != null && (scope == null || scope == state.scopeKey)) {
                try {
                    startActivity(Intent(Intent.ACTION_VIEW, (state.origin + "/" + route).toUri())
                        .addCategory(Intent.CATEGORY_BROWSABLE))
                } catch (_: ActivityNotFoundException) {
                    Toast.makeText(this@RouteActivity, R.string.route_browser_missing, Toast.LENGTH_LONG).show()
                }
            } else {
                if (route != null && scope != null) {
                    Toast.makeText(this@RouteActivity, R.string.route_expired, Toast.LENGTH_SHORT).show()
                }
                startActivity(Intent(this@RouteActivity, MainActivity::class.java))
            }
            finish()
        }
    }
}
