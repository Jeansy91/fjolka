package io.github.jeansy91.fjolka.ui

import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import io.github.jeansy91.fjolka.Fjolka
import io.github.jeansy91.fjolka.R
import io.github.jeansy91.fjolka.data.Prefs
import io.github.jeansy91.fjolka.net.HealthCheck
import io.github.jeansy91.fjolka.net.ServerAddress

/** Asks for the server's address and checks that a Fjolka answers there. */
class SetupActivity : ComponentActivity() {
    private lateinit var address: EditText
    private lateinit var connect: Button
    private lateinit var status: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContentView(R.layout.activity_setup)
        ViewCompat.setOnApplyWindowInsetsListener(findViewById(R.id.setup)) { view, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime(),
            )
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            WindowInsetsCompat.CONSUMED
        }
        address = findViewById(R.id.address)
        connect = findViewById(R.id.connect)
        status = findViewById(R.id.status)
        if (savedInstanceState == null) address.setText(Prefs(this).origin.orEmpty())
        connect.setOnClickListener { test() }
        address.setOnEditorActionListener { _, action, _ ->
            // IME_NULL: the Enter key of a real keyboard.
            (action == EditorInfo.IME_ACTION_GO || action == EditorInfo.IME_NULL).also { if (it) test() }
        }
    }

    private fun test() {
        if (!connect.isEnabled) return
        val candidates = ServerAddress.candidates(address.text.toString())
        if (candidates.isEmpty()) {
            show(getString(R.string.setup_invalid))
            return
        }
        connect.isEnabled = false
        show(getString(R.string.setup_testing))
        Fjolka.io.execute {
            val found = candidates.firstNotNullOfOrNull(HealthCheck::origin)
            runOnUiThread {
                if (isDestroyed) return@runOnUiThread
                connect.isEnabled = true
                if (found == null) show(getString(R.string.setup_unreachable)) else save(found)
            }
        }
    }

    private fun show(text: String) {
        status.text = text
        status.visibility = View.VISIBLE
    }

    private fun save(origin: String) {
        val prefs = Prefs(this)
        if (prefs.origin != origin) {
            if (prefs.origin != null) Fjolka.controller(this).reset()
            prefs.origin = origin
            Fjolka.updater(this).discard()
            prefs.themeBackground = null
        }
        // A fresh start: the old page and its bridge belong to the old server.
        startActivity(Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
        finish()
    }
}
