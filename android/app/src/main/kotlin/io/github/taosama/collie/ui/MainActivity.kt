package io.github.taosama.collie.ui

import android.content.ActivityNotFoundException
import android.content.Intent
import android.os.Bundle
import android.util.Log
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.annotation.StringRes
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.taosama.collie.CollieApplication
import io.github.taosama.collie.R
import io.github.taosama.collie.sync.CompanionRuntime
import io.github.taosama.collie.sync.SyncStatus
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        val runtime = (application as CollieApplication).runtime
        setContent { CompanionTheme { CompanionScreen(runtime) } }
    }

    @Composable
    private fun CompanionScreen(runtime: CompanionRuntime) {
        val state by runtime.state.collectAsStateWithLifecycle()
        var settingsOpen by rememberSaveable(state.scopeKey) { mutableStateOf(false) }
        var ready by remember { mutableStateOf(false) }
        LaunchedEffect(runtime) {
            runtime.awaitReady()
            ready = true
        }
        var permissionRevision by remember { mutableIntStateOf(0) }
        LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { permissionRevision++ }
        val permissions = remember(state.origin, state.scopeKey, permissionRevision) {
            state.origin?.let { runtime.notifications.permissionStatus() }
        }
        val snackbar = remember { SnackbarHostState() }
        val screenScope = rememberCoroutineScope()
        val showMessage: (Int) -> Unit = { screenScope.launch { snackbar.showSnackbar(getString(it)) } }
        val openIntent: (Intent) -> Unit = { intent ->
            try {
                startActivity(intent)
            } catch (error: ActivityNotFoundException) {
                Log.i("Collie", "Activity unavailable: ${error.javaClass.simpleName}")
                showMessage(R.string.companion_no_activity)
            } catch (error: SecurityException) {
                Log.i("Collie", "Activity inaccessible: ${error.javaClass.simpleName}")
                showMessage(R.string.companion_no_activity)
            }
        }
        val openRoute: (String) -> Unit = { route ->
            openIntent(Routes.intent(this, route, state.scopeKey))
        }

        BackHandler(enabled = settingsOpen && state.origin != null) { settingsOpen = false }
        Scaffold(
            snackbarHost = { SnackbarHost(snackbar) },
            containerColor = MaterialTheme.colorScheme.background,
        ) { padding ->
            Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.TopCenter) {
                val page = Modifier.widthIn(max = 640.dp).fillMaxWidth()
                when {
                    !ready -> CircularProgressIndicator(Modifier.align(Alignment.Center))
                    state.origin != null -> Column(page) {
                        DestinationTabs(settingsOpen) { settingsOpen = it }
                        if (settingsOpen) {
                            CompanionSettings(runtime, state, requireNotNull(permissions), openIntent, showMessage) {
                                permissionRevision++
                            }
                        } else {
                            DashboardScreen(
                                state,
                                runtime::requestSync,
                                openRoute,
                                showPermissionSetup = permissions?.let { !it.notificationsEnabled || !it.promotionAllowed }
                                    ?: false,
                                onPermissionSetup = { settingsOpen = true },
                            )
                        }
                    }
                    else -> PairingScreen(
                        message = state.message,
                        defaultName = stringResource(R.string.app_name),
                        onPair = runtime::pair,
                        modifier = Modifier.widthIn(max = 448.dp).fillMaxWidth(),
                    )
                }
            }
        }
    }
}

@Composable
private fun DestinationTabs(settingsOpen: Boolean, onChange: (Boolean) -> Unit) {
    val colors = MaterialTheme.colorScheme
    Column(Modifier.fillMaxWidth()) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = PagePadding, vertical = 6.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                Modifier.weight(1f),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Image(painterResource(R.mipmap.ic_collie), contentDescription = null, modifier = Modifier.size(24.dp))
                Text(stringResource(R.string.app_name), style = MaterialTheme.typography.titleSmall)
            }
            Surface(
                shape = CompanionControlShape,
                color = colors.surfaceContainerLow,
                border = BorderStroke(1.dp, colors.outlineVariant),
            ) {
                Row(Modifier.selectableGroup().padding(horizontal = 3.dp)) {
                    DestinationTab(R.string.companion_tab_mailbox, !settingsOpen) { onChange(false) }
                    DestinationTab(R.string.companion_settings, settingsOpen) { onChange(true) }
                }
            }
        }
        CompanionDivider()
    }
}

@Composable
private fun DestinationTab(@StringRes label: Int, selected: Boolean, onClick: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Box(
        Modifier.heightIn(min = 48.dp).selectable(selected, role = Role.Tab, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        val shape = RoundedCornerShape(7.dp)
        val fill = if (selected) {
            Modifier.clip(shape).background(colors.primaryContainer)
        } else {
            Modifier
        }
        Text(
            stringResource(label),
            modifier = fill.padding(horizontal = 12.dp, vertical = 6.dp),
            color = if (selected) colors.onPrimaryContainer else colors.onSurfaceVariant,
            textAlign = TextAlign.Center,
            style = MaterialTheme.typography.labelLarge,
        )
    }
}

@StringRes
internal fun SyncStatus.label(): Int = when (this) {
    SyncStatus.UNPAIRED -> R.string.companion_repair_title
    SyncStatus.CONNECTING -> R.string.companion_connecting
    SyncStatus.SYNCED -> R.string.companion_synced
    SyncStatus.OFFLINE -> R.string.companion_offline
}
