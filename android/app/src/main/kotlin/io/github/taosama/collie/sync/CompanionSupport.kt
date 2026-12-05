package io.github.taosama.collie.sync

import org.json.JSONArray
import org.json.JSONObject

internal class CheckInFlight {
    private val ids = mutableSetOf<String>()
    fun begin(id: String) = ids.add(id)
    fun end(id: String) = ids.remove(id)
}

internal fun discardSettled(payload: JSONObject, ids: Set<String>): JSONObject {
    val pending = payload.optJSONArray("pending") ?: return payload
    if (ids.isEmpty()) return payload
    val remaining = JSONArray()
    for (index in 0 until pending.length()) {
        val item = pending.optJSONObject(index) ?: continue
        if (item.optString("id") !in ids) remaining.put(item)
    }
    return JSONObject(payload.toString()).put("pending", remaining)
}
