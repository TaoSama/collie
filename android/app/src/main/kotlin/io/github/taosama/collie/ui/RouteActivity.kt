package io.github.taosama.collie.ui

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.core.net.toUri
import androidx.lifecycle.lifecycleScope
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.R
import io.github.taosama.collie.sync.CompanionState
import kotlinx.coroutines.launch

class RouteActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val route = Routes.route(intent)
        val scope = Routes.expectedScope(intent)
        val runtime = (application as CollieApplication).runtime
        lifecycleScope.launch {
            runtime.awaitReady()
            if (!openHubRoute(runtime.state.value, route, scope)) {
                if (route != null && scope != null) {
                    Toast.makeText(this@RouteActivity, R.string.route_expired, Toast.LENGTH_SHORT).show()
                }
                startActivity(Intent(this@RouteActivity, MainActivity::class.java))
            }
            finish()
        }
    }
}

internal fun Activity.openHubRoute(state: CompanionState, route: String?, expectedScope: String?): Boolean {
    val origin = state.origin ?: return false
    if (route == null || !Routes.valid(route) || expectedScope != null && expectedScope != state.scopeKey) {
        return false
    }
    try {
        startActivity(Intent(Intent.ACTION_VIEW, (origin + "/" + route).toUri()).addCategory(Intent.CATEGORY_BROWSABLE))
    } catch (_: ActivityNotFoundException) {
        Toast.makeText(this, R.string.route_browser_missing, Toast.LENGTH_LONG).show()
    }
    return true
}
