package io.github.taosama.collie

import android.app.Application
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import io.github.taosama.collie.sync.CompanionRuntime

class CollieApplication : Application(), DefaultLifecycleObserver {
    lateinit var runtime: CompanionRuntime
        private set

    override fun onCreate() {
        super<Application>.onCreate()
        runtime = CompanionRuntime(this)
        ProcessLifecycleOwner.get().lifecycle.addObserver(this)
    }

    override fun onStart(owner: LifecycleOwner) = runtime.setForeground(true)
    override fun onStop(owner: LifecycleOwner) = runtime.setForeground(false)
}
