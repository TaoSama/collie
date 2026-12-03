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
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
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
        Scaffold(snackbarHost = { SnackbarHost(snackbar) }) { padding ->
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
                        modifier = page,
                    )
                }
            }
        }
    }
}

@Composable
private fun DestinationTabs(settingsOpen: Boolean, onChange: (Boolean) -> Unit) {
    PrimaryTabRow(selectedTabIndex = if (settingsOpen) 1 else 0) {
        Tab(
            selected = !settingsOpen,
            onClick = { onChange(false) },
            text = { Text(stringResource(R.string.companion_tab_mailbox)) },
        )
        Tab(
            selected = settingsOpen,
            onClick = { onChange(true) },
            text = { Text(stringResource(R.string.companion_settings)) },
        )
    }
}

internal val PagePadding = 20.dp

private val LightColors = lightColorScheme(
    primary = Color(0xFF17191C),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFE5E7EB),
    onPrimaryContainer = Color(0xFF17191C),
    secondaryContainer = Color(0xFFE5E7EB),
    onSecondaryContainer = Color(0xFF17191C),
    background = Color(0xFFEEEFF0),
    onBackground = Color(0xFF17191C),
    surface = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFF6F7F8),
    surfaceContainerHighest = Color(0xFFE3E6EA),
    onSurface = Color(0xFF17191C),
    onSurfaceVariant = Color(0xFF515760),
    outline = Color(0xFF6A727D),
    outlineVariant = Color(0xFFD9DCE0),
    tertiary = Color(0xFF1C654B),
    tertiaryContainer = Color(0xFFD6EAE1),
    onTertiaryContainer = Color(0xFF14382C),
    error = Color(0xFFA02333),
    errorContainer = Color(0xFFFBE2DF),
    onErrorContainer = Color(0xFF681627),
)

private val DarkColors = darkColorScheme(
    primary = Color(0xFFF0F2F6),
    onPrimary = Color(0xFF17191C),
    primaryContainer = Color(0xFF353A42),
    onPrimaryContainer = Color(0xFFF1F2F5),
    secondaryContainer = Color(0xFF353A42),
    onSecondaryContainer = Color(0xFFF1F2F5),
    background = Color(0xFF121417),
    onBackground = Color(0xFFF1F2F5),
    surface = Color(0xFF1C1F24),
    surfaceContainerLow = Color(0xFF24282E),
    surfaceContainerHighest = Color(0xFF383E48),
    onSurface = Color(0xFFF1F2F5),
    onSurfaceVariant = Color(0xFFADB5C0),
    outline = Color(0xFF969EAA),
    outlineVariant = Color(0xFF383E48),
    tertiary = Color(0xFF8AD2B2),
    tertiaryContainer = Color(0xFF23473D),
    onTertiaryContainer = Color(0xFFBCEAD8),
    error = Color(0xFFFF9EA9),
    errorContainer = Color(0xFF671E2C),
    onErrorContainer = Color(0xFFFFDADB),
)

@Composable
private fun CompanionTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (isSystemInDarkTheme()) DarkColors else LightColors, content = content)
}

@StringRes
internal fun SyncStatus.label(): Int = when (this) {
    SyncStatus.UNPAIRED -> R.string.companion_repair_title
    SyncStatus.CONNECTING -> R.string.companion_connecting
    SyncStatus.SYNCED -> R.string.companion_synced
    SyncStatus.OFFLINE -> R.string.companion_offline
}
