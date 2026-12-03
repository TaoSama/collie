package io.github.taosama.collie.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import io.github.taosama.collie.R
import io.github.taosama.collie.data.HubHttpException
import java.io.IOException
import java.security.GeneralSecurityException
import java.util.Locale
import kotlinx.coroutines.launch

@Composable
internal fun PairingScreen(
    message: String?,
    defaultName: String,
    onPair: suspend (String, String, String) -> Unit,
    modifier: Modifier = Modifier,
) {
    var origin by rememberSaveable { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var deviceName by rememberSaveable { mutableStateOf(defaultName) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<Int?>(null) }
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current

    Column(
        modifier.imePadding().verticalScroll(rememberScrollState()).padding(PagePadding),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text(defaultName, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(
            stringResource(if (message == null) R.string.companion_pair_title else R.string.companion_repair_title),
            modifier = Modifier.semantics { heading() },
            style = MaterialTheme.typography.headlineMedium,
        )
        Text(stringResource(R.string.companion_pair_help), style = MaterialTheme.typography.bodyLarge)
        message?.let { PairingMessage(it) }
        OutlinedTextField(
            value = origin,
            onValueChange = { origin = it },
            label = { Text(stringResource(R.string.companion_pair_origin)) },
            modifier = Modifier.fillMaxWidth(),
            enabled = !busy,
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next),
        )
        OutlinedTextField(
            value = code,
            onValueChange = { code = it },
            label = { Text(stringResource(R.string.companion_pair_code)) },
            modifier = Modifier.fillMaxWidth(),
            enabled = !busy,
            singleLine = true,
            textStyle = MaterialTheme.typography.bodyLarge.copy(fontFamily = FontFamily.Monospace),
            keyboardOptions = KeyboardOptions(
                keyboardType = KeyboardType.Ascii,
                capitalization = KeyboardCapitalization.Characters,
                autoCorrectEnabled = false,
                imeAction = ImeAction.Next,
            ),
        )
        OutlinedTextField(
            value = deviceName,
            onValueChange = { deviceName = it },
            label = { Text(stringResource(R.string.companion_pair_name)) },
            modifier = Modifier.fillMaxWidth(),
            enabled = !busy,
            singleLine = true,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
        )
        error?.let { PairingMessage(stringResource(it)) }
        Button(
            onClick = {
                busy = true
                error = null
                focus.clearFocus()
                scope.launch {
                    try {
                        onPair(origin.trim(), code.trim().uppercase(Locale.ROOT), deviceName.trim())
                        code = ""
                    } catch (_: IllegalArgumentException) {
                        error = R.string.companion_pair_address_invalid
                    } catch (failure: HubHttpException) {
                        error = if (failure.status in 400..499) {
                            R.string.companion_pair_rejected
                        } else {
                            R.string.companion_pair_unavailable
                        }
                    } catch (_: IOException) {
                        error = R.string.companion_pair_unavailable
                    } catch (_: GeneralSecurityException) {
                        error = R.string.companion_pair_failed
                    } finally {
                        busy = false
                    }
                }
            },
            enabled = !busy && origin.isNotBlank() && code.isNotBlank() && deviceName.isNotBlank(),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (busy) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                Text(stringResource(if (busy) R.string.companion_pair_busy else R.string.companion_pair_submit))
            }
        }
    }
}

@Composable
private fun PairingMessage(text: String) {
    Text(
        text,
        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        color = MaterialTheme.colorScheme.error,
        style = MaterialTheme.typography.bodyMedium,
    )
}
