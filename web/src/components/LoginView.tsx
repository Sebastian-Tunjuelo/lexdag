import { useState, type FormEvent } from "react";
import { ShieldCheck } from "lucide-react";
import { login, type LoginOutputBody } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

interface LoginViewProps {
  sessionNotice?: string | null;
  onSuccess: (session: LoginOutputBody) => void;
}

export function LoginView({ sessionNotice, onSuccess }: LoginViewProps) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [emailError, setEmailError] = useState<string | null>(null);
  const [passwordError, setPasswordError] = useState<string | null>(null);

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setErrorMessage(null);
    setEmailError(null);
    setPasswordError(null);

    const trimmedEmail = email.trim();
    let hasValidationError = false;
    if (!trimmedEmail || !trimmedEmail.includes("@")) {
      setEmailError("Ingresa un correo electrónico válido.");
      hasValidationError = true;
    }
    if (!password) {
      setPasswordError("Ingresa tu contraseña.");
      hasValidationError = true;
    }
    if (hasValidationError) return;

    setSubmitting(true);
    try {
      const result = await login(trimmedEmail, password);
      setPassword("");
      onSuccess(result);
    } catch (err) {
      if (isApiProblemError(err)) {
        setErrorMessage(err.detail);
      } else {
        setErrorMessage(
          "No fue posible iniciar sesión. Verifica tu conexión con lexdagd.",
        );
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <main data-testid="login-view" className="flex min-h-screen flex-col items-center justify-center bg-[#FAF8F4] px-4 py-12">
      <div className="w-full max-w-md space-y-6">
        <div className="flex flex-col items-center text-center">
          <div className="mb-3 inline-flex h-11 w-11 items-center justify-center rounded-lg border border-[#C8C0B2] bg-[#F3EFE7] text-[#1E3A5F]">
            <ShieldCheck className="h-6 w-6" aria-hidden="true" />
          </div>
          <h1 className="font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
            lexdag
          </h1>
          <p className="mt-1 text-sm text-[#545863]">
            Gobernanza contractual verificable · Control humano (HITL)
          </p>
        </div>

        <Card>
          <CardHeader>
            <CardTitle>Iniciar sesión</CardTitle>
            <CardDescription>
              Accede con tu sesión humana opaca para revisar y fusionar
              propuestas de cambio.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {sessionNotice ? (
              <Alert variant="warning" role="alert" aria-live="polite">
                <AlertTitle>Sesión finalizada</AlertTitle>
                <AlertDescription>{sessionNotice}</AlertDescription>
              </Alert>
            ) : null}

            {errorMessage ? (
              <Alert data-testid="login-error-alert" variant="danger" role="alert" aria-live="assertive">
                <AlertTitle>No se pudo iniciar sesión</AlertTitle>
                <AlertDescription>{errorMessage}</AlertDescription>
              </Alert>
            ) : null}

            <form data-testid="login-form" onSubmit={handleSubmit} noValidate className="space-y-4">
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="login-email">
                    Correo electrónico
                  </FieldLabel>
                  <Input
                    id="login-email"
                    data-testid="login-email-input"
                    name="email"
                    type="email"
                    autoComplete="email"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    placeholder="approver@demo.lexdag.local"
                    aria-invalid={Boolean(emailError)}
                    aria-describedby={emailError ? "login-email-err" : undefined}
                    disabled={submitting}
                    required
                  />
                  {emailError ? (
                    <FieldError id="login-email-err">{emailError}</FieldError>
                  ) : null}
                </Field>

                <Field>
                  <FieldLabel htmlFor="login-password">Contraseña</FieldLabel>
                  <Input
                    id="login-password"
                    data-testid="login-password-input"
                    name="password"
                    type="password"
                    autoComplete="current-password"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="••••••••••••"
                    aria-invalid={Boolean(passwordError)}
                    aria-describedby={
                      passwordError ? "login-password-err" : undefined
                    }
                    disabled={submitting}
                    required
                  />
                  {passwordError ? (
                    <FieldError id="login-password-err">
                      {passwordError}
                    </FieldError>
                  ) : null}
                </Field>
              </FieldGroup>

              <Button data-testid="login-submit-button" type="submit" className="w-full" disabled={submitting}>
                {submitting ? "Iniciando sesión…" : "Iniciar sesión"}
              </Button>
            </form>
          </CardContent>
        </Card>

        <p className="text-center text-xs leading-relaxed text-[#545863]">
          <strong>Aviso legal:</strong> lexdag es una herramienta técnica de
          gestión y trazabilidad documental. No constituye asesoría legal.
        </p>
      </div>
    </main>
  );
}
