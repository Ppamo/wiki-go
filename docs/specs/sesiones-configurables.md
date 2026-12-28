# Spec: duración de sesión configurable y renovación por uso

| | |
|---|---|
| Estado | Implementada |
| Fecha | 2026-12-28 |
| Alcance | Sesiones de login. Los tokens de acceso personal no cambian |

## 1. Contexto

`auth.CreateSession` fija el vencimiento al hacer login, con valores escritos en el
código: 24 horas, o 30 días con "mantener sesión iniciada". Nada lo extiende después,
así que un usuario activo pierde la sesión igual que uno inactivo.

## 2. Objetivos y no objetivos

**Objetivos**

1. Configurar los plazos en `security`, desde `config.yaml` y desde la pestaña Seguridad.
2. Que cada acceso autenticado extienda la sesión, hasta un máximo configurable contado
   desde el login.
3. Que un cambio de configuración rija también para las sesiones abiertas, sin reiniciar.

**No objetivos**

- Avisar al usuario antes de que venza la sesión.
- Listar o cerrar sesiones individuales.
- Plazos distintos por rol o grupo.

## 3. Configuración

```yaml
security:
    session:
        # Hours without activity before a session expires
        idle_hours: 24
        # Same, for sessions started with "keep me logged in"
        persistent_idle_hours: 720
        # Maximum session age in hours since login, regardless of activity
        max_hours: 2160
```

| Clave | Predeterminado | Reemplaza a |
|---|---|---|
| `idle_hours` | 24 (1 día) | `3600 * 24` |
| `persistent_idle_hours` | 720 (30 días) | `3600 * 24 * 30` |
| `max_hours` | 2160 (90 días) | Nuevo |

**Validación:** `1 <= idle_hours <= persistent_idle_hours <= max_hours <= 8760`. El tope
de un año evita prometer más de lo que duran las cookies: Chrome las limita a 400 días.

- **API:** los valores inválidos responden `400` y no cambian nada.
- **`config.yaml` editado a mano:** si el grupo es inválido, se usan los tres valores
  predeterminados, se registra una advertencia y el archivo se reescribe con ellos. Un
  `0` no puede dejar a todos afuera.

`ensureCompleteConfig` agrega la sección a las instalaciones existentes en el primer
arranque.

## 4. Comportamiento

### 4.1 Regla de vencimiento

```
idle      = persistent_idle_hours si la sesión es persistente; si no, idle_hours
ExpiresAt = min(ahora + idle, CreatedAt + max_hours)
```

Con los valores predeterminados:

| Caso | Termina |
|---|---|
| Sesión normal sin uso | A las 24 horas del último acceso |
| Sesión normal usada a diario | A los 90 días del login |
| Sesión persistente sin uso | A los 30 días del último acceso |
| Sesión persistente usada cada semana | A los 90 días del login |

### 4.2 Qué cuenta como acceso

Todo request que resuelva una sesión válida con `lookupSession`: páginas, API y MCP con
token de sesión. Los archivos de `/static/` no resuelven sesión y no cuentan. Los
tokens personales (`wgo_pat_`) usan otro camino y conservan su propio `expires_at`.

### 4.3 Dónde se renueva

En `lookupSession`, que ya toma el mutex y actualiza `LastAccessed`. No hace falta
middleware ni cambiar los handlers que llaman a `GetSession`.

Guardar `sessions.json` en cada request sería costoso, porque se reescribe completo. Por
eso la renovación se aplica solo si adelanta `ExpiresAt` en al menos
`min(idle / 10, 1 hora)`, o si alcanza el máximo. Consecuencia aceptada: una sesión
puede vencer hasta ese margen antes de cumplir el plazo de inactividad.

Si falla la escritura, se registra el error y la renovación sigue vigente en memoria.

### 4.4 Cookies

`session_token` y `session_user` se emiten una sola vez, en el login, con
`MaxAge = max_hours`. El vencimiento por inactividad lo decide solo el servidor.

Alternativa descartada: reenviar las cookies en cada renovación. Obliga a un middleware
que escriba antes que cada handler, a excluir login y logout, y pone el token en
respuestas `GET` que un proxy podría guardar en caché.

Costo aceptado: el navegador puede conservar la cookie de una sesión ya vencida. No da
acceso, porque el servidor la rechaza.

### 4.5 Cambios de configuración con sesiones abiertas

| Cambio | Efecto en las sesiones abiertas |
|---|---|
| Bajar un plazo | Inmediato: `ExpiresAt = min(ExpiresAt, LastAccessed + idle, CreatedAt + max)` |
| Subir la inactividad | Desde el siguiente acceso |
| Subir el máximo | Solo sesiones nuevas de navegador: las cookies ya emitidas conservan su `MaxAge` |

Bajar el máximo puede cerrar la sesión del propio administrador si es más antigua que el
nuevo límite. El formulario lo advierte en su texto de ayuda.

El recálculo corre también al arrancar, para cubrir ediciones a mano de `config.yaml`.

### 4.6 Sesiones anteriores a la actualización

`Session` incorpora `Kind` (`"standard"` o `"persistent"`). Si falta al cargar
`sessions.json`, se deduce: es persistente si `ExpiresAt - CreatedAt` supera 48 horas. No
sirve comparar con 24 exactas, porque el código anterior tomaba las dos fechas por
separado y la resta las excede por nanosegundos. El campo se guarda siempre, porque tras
una renovación esa resta deja de ser confiable.

Nadie queda desconectado al actualizar, pero estas sesiones no duran más que su cookie
original. La renovación rinde por completo desde el siguiente login.

## 5. Problema existente que hay que corregir

Guardar la pestaña Seguridad hoy pone `passwordstrength` en `0`: el formulario envía solo
`login_ban` y `handleUpdateSecurity` copia el campo ausente como cero. bcrypt reemplaza
ese cero por su costo predeterminado, 10, así que las contraseñas nuevas quedan con
costo 10 en vez de 14, sin aviso.

El mismo patrón afectaría a `session`: un cliente que no conozca la sección enviaría
ceros. Los cambios en el handler:

1. Leer el cuerpo, tomar `configWriteMu` y decodificar **sobre los valores actuales**. Lo
   que no viene en el JSON conserva su valor.
2. Validar y guardar con `saveConfig`. Si falla, responder `500` sin cambiar la
   configuración en memoria. Hoy el error de escritura se ignora.
3. Publicar con `publishConfig`, que hoy este handler no llama. Sin eso, `auth` no se
   entera de los plazos nuevos.

Las instalaciones que ya tengan `passwordstrength: 0` deben corregirlo a mano.

## 6. Cambios en el código

| Archivo | Cambio |
|---|---|
| `internal/config/session_policy.go` (nuevo) | `SessionPolicy`, valores predeterminados y validación compartida por la API y la carga |
| `internal/config/config.go` | `Security.Session`, plantilla y sus dos `Sprintf` |
| `internal/auth/session_policy.go` (nuevo) | Cálculo de vencimiento, renovación y recálculo al bajar plazos |
| `internal/auth/auth.go` | `Session.Kind`; `CreateSession` y `lookupSession` |
| `internal/auth/token.go` | `SetConfig` recalcula las sesiones abiertas |
| `internal/auth/session_store.go` | Deducir `Kind` al cargar |
| `internal/handlers/security_settings.go` | Campo `session` y correcciones de §5 |
| `internal/resources/templates/settings-dialog.html` | Tres campos numéricos en horas |
| `internal/resources/static/js/settings-manager.js` | Cargar, validar el orden y enviar `session` |
| `internal/resources/langs/*.json` | Textos nuevos en los 23 idiomas; la casilla del login ya no dice "30 días", porque el plazo es configurable |
| `docs/openapi.yaml`, `README.md`, `SECURITY.md`, configuración del sitio demo | Documentar la sección y el nuevo ciclo de vida |

`lookupSession` lee los plazos de la copia inmutable que ya publica `auth.SetConfig`, así
que no compite con las escrituras de configuración. Si no hay copia, como en algunas
pruebas, usa los valores predeterminados.

## 7. Seguridad

- **El máximo es absoluto.** Un token robado que se use sin pausa deja de servir a los
  `max_hours` del login.
- **Sube la exposición por defecto.** Una sesión normal en uso pasa de durar 24 horas a
  un máximo de 90 días. Quien necesite algo más estricto debe bajar `max_hours`.
- **La revocación no cambia.** Cambiar la contraseña, bajar el rol, cambiar los grupos o
  borrar la cuenta sigue cerrando las sesiones. La renovación corre bajo el mismo mutex,
  así que no puede revivir una sesión revocada.

## 8. Pruebas (criterios de aceptación)

Las pruebas de tiempo usan un reloj inyectable en `auth`, sin esperas reales.

**`internal/auth`**

1. Cada tipo de sesión nace con su plazo configurado y la cookie con `max_hours`.
2. Un acceso extiende `ExpiresAt`; sin accesos, la sesión vence.
3. Con uso continuo, la sesión termina exactamente en `CreatedAt + max_hours`.
4. Dos accesos seguidos producen una sola escritura en disco.
5. Una renovación guardada sobrevive a recargar el almacén.
6. Bajar plazos acorta las sesiones abiertas; subirlos no revive ninguna vencida.
7. Una sesión sin `Kind` se clasifica bien, y una normal renovada sigue siendo normal.
8. Los tokens personales no se renuevan.
9. Accesos y revocación concurrentes pasan con `-race`.

**`internal/config` e `internal/handlers`**

10. Un `config.yaml` sin `session` recibe los predeterminados y conserva el resto.
11. Un grupo inválido en el archivo usa los predeterminados.
12. La API rechaza valores fuera de rango o de orden sin cambiar nada.
13. Enviar solo `login_ban` conserva `session` y `PasswordStrength`.
14. Los plazos guardados por la API rigen sin reiniciar.

## 9. Orden de implementación

1. Corregir el handler de seguridad (§5). Sirve por sí solo.
2. Configuración y plazos parametrizados, sin renovación.
3. Renovación, máximo y recálculo de sesiones abiertas.
4. Formulario, traducciones y documentación.

## 10. Decisiones

1. **Un solo máximo** para ambos tipos de sesión, con 90 días como valor predeterminado.
   La casilla del login elige cuánta inactividad se tolera.
2. **Horas como unidad.** `login_ban` usa segundos, pero 30 días serían `2592000`. Las
   horas impiden plazos de inactividad menores a una hora.
