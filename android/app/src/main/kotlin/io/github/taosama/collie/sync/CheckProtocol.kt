package io.github.taosama.collie.sync

import io.github.taosama.collie.data.HubHttpException
import org.json.JSONObject
import java.io.IOException

internal enum class CheckResult(val message: String) {
    ACKNOWLEDGED("已看"),
    ALREADY_CLOSED("这条待答已处理"),
    REFRESHED("待答已刷新，请再点一次「已看」"),
    CHANGED("待答状态已刷新，请打开查看"),
    STILL_OPEN("待答仍开放，请确认后再试"),
    UNVERIFIED("结果待核对，已保留上次同步"),
    SESSION_CHANGED("配对已变化"),
}

internal class CheckProtocol(
    private val readDecision: suspend (String) -> JSONObject,
    private val refreshPending: suspend (String) -> Boolean,
    private val postCheck: suspend (String) -> JSONObject,
    private val isCurrent: () -> Boolean,
) {
    suspend fun run(id: String, fresh: Boolean): CheckResult {
        if (!isCurrent()) return CheckResult.SESSION_CHANGED
        try {
            if (!fresh) {
                return if (refreshPending(id)) CheckResult.REFRESHED else CheckResult.ALREADY_CLOSED
            }
            if (!isOpenCheck(readDecision(id), id)) {
                return if (refreshPending(id)) CheckResult.CHANGED else CheckResult.ALREADY_CLOSED
            }
            if (!isCurrent()) return CheckResult.SESSION_CHANGED
            if (!postCheck(id).optBoolean("ok")) throw IOException("Hub 未确认回执")
            return CheckResult.ACKNOWLEDGED
        } catch (error: IOException) {
            error.throwIfUnauthorized()
            return reconcile(id, error)
        }
    }

    private suspend fun reconcile(id: String, error: IOException): CheckResult {
        if (!isCurrent()) return CheckResult.SESSION_CHANGED
        val open = try {
            isOpenCheck(readDecision(id), id)
        } catch (failure: IOException) {
            failure.throwIfUnauthorized()
            if (failure is HubHttpException && failure.status == 404) false else null
        }
        val present = try {
            refreshPending(id)
        } catch (failure: IOException) {
            failure.throwIfUnauthorized()
            return CheckResult.UNVERIFIED
        }
        return when {
            !present -> CheckResult.ALREADY_CLOSED
            open == false || error is HubHttpException && SyncPolicy.settleStatus(error.status) -> CheckResult.CHANGED
            open == true -> CheckResult.STILL_OPEN
            else -> CheckResult.UNVERIFIED
        }
    }

    private fun IOException.throwIfUnauthorized() {
        if (this is HubHttpException && status == 401) throw this
    }

    private fun isOpenCheck(decision: JSONObject, id: String) =
        decision.optString("id") == id && decision.optString("status") == "open" &&
            decision.optString("kind") == "check"
}
